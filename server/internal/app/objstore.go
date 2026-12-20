package app

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

// objectStore talks to a private S3-compatible bucket (Cloudflare R2 today; AWS S3 or MinIO by changing only the
// settings). It does two jobs:
//
//   - It makes presigned links (AWS Signature Version 4 in the query string). A phone uploads a video straight
//     to the bucket and plays it straight from the bucket, so video bytes never pass through this server and the
//     bucket keys never leave it. A link allows one method on one object for a short time, nothing else.
//   - It asks the bucket about an object (size, first bytes) and deletes it, by calling its own presigned links.
//
// Only the standard library is used: the signature is about 60 lines, and an SDK would be the server's largest
// dependency. TestPresignMatchesAWSExample pins the signature to the worked example in the AWS documentation.
type objectStore struct {
	base     string // scheme://host of the bucket service, no trailing slash
	host     string
	bucket   string
	region   string
	keyID    string
	secret   string
	client   *http.Client
	now      func() time.Time
	disabled bool
}

const (
	objStoreTimeout = 10 * time.Second
	sigV4Algorithm  = "AWS4-HMAC-SHA256"
	sigV4MaxExpiry  = 7 * 24 * time.Hour // the longest life S3 gives a presigned link
)

var errObjectMissing = errors.New("object store: no such object")

func newObjectStore(endpoint, bucket, region, keyID, secret string) *objectStore {
	s := &objectStore{bucket: bucket, region: region, keyID: keyID, secret: secret, now: time.Now,
		client: &http.Client{Timeout: objStoreTimeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	u, err := url.Parse(endpoint)
	if err != nil || u.Host == "" || bucket == "" || keyID == "" || secret == "" {
		s.disabled = true
		return s
	}
	s.base, s.host = u.Scheme+"://"+u.Host, u.Host
	return s
}

func (s *objectStore) on() bool { return s != nil && !s.disabled }

// awsEscape is RFC 3986 percent-encoding as Signature Version 4 wants it: everything except the unreserved
// characters is encoded, in upper-case hex. A path keeps its slashes.
func awsEscape(v string, keepSlash bool) string {
	var b strings.Builder
	for i := 0; i < len(v); i++ {
		c := v[i]
		switch {
		case c >= 'A' && c <= 'Z', c >= 'a' && c <= 'z', c >= '0' && c <= '9', c == '-', c == '_', c == '.', c == '~', c == '/' && keepSlash:
			b.WriteByte(c)
		default:
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

func hmacSHA256(key []byte, data string) []byte {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(data))
	return m.Sum(nil)
}

// sigV4Query returns the signed query string for one request. path is the unescaped absolute path; headers are
// the request headers the signature covers besides Host (the caller must send exactly these values).
func sigV4Query(method, host, path, region, keyID, secret string, headers map[string]string, expires time.Duration, at time.Time) string {
	at = at.UTC()
	day, stamp := at.Format("20060102"), at.Format("20060102T150405Z")
	scope := day + "/" + region + "/s3/aws4_request"
	signed := map[string]string{"host": host}
	for k, v := range headers {
		signed[strings.ToLower(k)] = strings.TrimSpace(v)
	}
	names := make([]string, 0, len(signed))
	for k := range signed {
		names = append(names, k)
	}
	sort.Strings(names)
	var canonicalHeaders strings.Builder
	for _, k := range names {
		canonicalHeaders.WriteString(k + ":" + signed[k] + "\n")
	}
	// the names are already in the order the canonical query needs
	query := "X-Amz-Algorithm=" + sigV4Algorithm +
		"&X-Amz-Credential=" + awsEscape(keyID+"/"+scope, false) +
		"&X-Amz-Date=" + stamp +
		"&X-Amz-Expires=" + strconv.Itoa(int(expires/time.Second)) +
		"&X-Amz-SignedHeaders=" + awsEscape(strings.Join(names, ";"), false)
	canonical := strings.Join([]string{method, awsEscape(path, true), query, canonicalHeaders.String(), strings.Join(names, ";"), "UNSIGNED-PAYLOAD"}, "\n")
	sum := sha256.Sum256([]byte(canonical))
	toSign := strings.Join([]string{sigV4Algorithm, stamp, scope, hex.EncodeToString(sum[:])}, "\n")
	key := hmacSHA256(hmacSHA256(hmacSHA256(hmacSHA256([]byte("AWS4"+secret), day), region), "s3"), "aws4_request")
	return query + "&X-Amz-Signature=" + hex.EncodeToString(hmacSHA256(key, toSign))
}

// presign makes a link that allows one method on one object until it expires. For an upload, pass the
// Content-Type and Content-Length the client must send: a different type or size no longer matches the signature.
func (s *objectStore) presign(method, key string, expires time.Duration, headers map[string]string) string {
	if expires > sigV4MaxExpiry {
		expires = sigV4MaxExpiry
	}
	path := "/" + s.bucket + "/" + key
	return s.base + awsEscape(path, true) + "?" + sigV4Query(method, s.host, path, s.region, s.keyID, s.secret, headers, expires, s.now())
}

func (s *objectStore) call(ctx context.Context, method, key string, header http.Header) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, s.presign(method, key, time.Minute, nil), nil)
	if err != nil {
		return nil, err
	}
	for k, v := range header {
		req.Header[k] = v
	}
	return s.client.Do(req)
}

// stat returns the stored size and content type of an object, or errObjectMissing.
func (s *objectStore) stat(ctx context.Context, key string) (size int64, contentType string, err error) {
	res, err := s.call(ctx, http.MethodHead, key, nil)
	if err != nil {
		return 0, "", err
	}
	defer res.Body.Close()
	switch {
	case res.StatusCode == http.StatusNotFound:
		return 0, "", errObjectMissing
	case res.StatusCode != http.StatusOK:
		return 0, "", fmt.Errorf("object store: HEAD answered %d", res.StatusCode)
	case res.ContentLength < 0:
		return 0, "", errors.New("object store: HEAD gave no size")
	}
	return res.ContentLength, res.Header.Get("Content-Type"), nil
}

// head returns up to n first bytes of an object: enough to see what kind of file it really is.
func (s *objectStore) head(ctx context.Context, key string, n int) ([]byte, error) {
	res, err := s.call(ctx, http.MethodGet, key, http.Header{"Range": {"bytes=0-" + strconv.Itoa(n-1)}})
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case http.StatusOK, http.StatusPartialContent:
		return io.ReadAll(io.LimitReader(res.Body, int64(n)))
	case http.StatusNotFound:
		return nil, errObjectMissing
	}
	return nil, fmt.Errorf("object store: GET answered %d", res.StatusCode)
}

// remove deletes an object. Deleting one that is already gone is a success.
func (s *objectStore) remove(ctx context.Context, key string) error {
	res, err := s.call(ctx, http.MethodDelete, key, nil)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode/100 == 2 || res.StatusCode == http.StatusNotFound {
		return nil
	}
	return fmt.Errorf("object store: DELETE answered %d", res.StatusCode)
}
