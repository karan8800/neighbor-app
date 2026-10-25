package app

import (
	"bytes"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestAdminPrivateFilesRejectUnrelatedStaff(t *testing.T) {
	_, client := setup(t)
	staff, customer := client("staff"), client("customer")
	sid := staff.login("+919999900001", 12.91, 77.64, "Staff")
	customer.login("+919876558001", 12.91, 77.64, "Customer")
	_, file := customer.uploadRaw("?kind=pdf", fakePDF)
	path := "/v1/uploads/" + file["id"].(string)
	for _, scope := range []string{"operations", "support", "finance"} {
		t.Run(scope, func(t *testing.T) {
			if _, err := testApp.db.Exec(`UPDATE users SET admin_scope=$1 WHERE public_id=$2`, scope, sid); err != nil {
				t.Fatal(err)
			}
			for _, locked := range []bool{false, true} {
				if locked {
					staff.must("POST", "/v1/admin/pin/lock", nil)
				} else {
					staff.must("POST", "/v1/admin/pin/unlock", map[string]any{"pin": testPin})
				}
				res, body := staff.get(path, nil)
				if res.StatusCode != 404 || bytes.Contains(body, fakePDF) {
					t.Errorf("private file disclosed to %s locked=%v: %d", scope, locked, res.StatusCode)
				}
				if code, _ := staff.do("POST", path+"/link", nil); code != 404 {
					t.Errorf("private link minted by %s locked=%v: %d", scope, locked, code)
				}
			}
		})
	}
}

func TestAdminPrivateFilesOwnerRequiresLiveUnlockAndAudit(t *testing.T) {
	for _, store := range []string{"db", "disk"} {
		t.Run(store, func(t *testing.T) {
			_, client := setup(t)
			testApp.cfg.OwnerPhones = []string{"+919999900001"}
			testApp.cfg.UploadStore = store
			owner, customer := client("owner"), client("customer")
			oid := owner.login("+919999900001", 12.91, 77.64, "Owner")
			customer.login("+919876558002", 12.91, 77.64, "Customer")
			_, file := customer.uploadRaw("?kind=pdf", fakePDF)
			id := file["id"].(string)
			path := "/v1/uploads/" + id
			res, body := owner.get(path, nil)
			if res.StatusCode != 200 || !bytes.Equal(body, fakePDF) || !strings.Contains(res.Header.Get("Cache-Control"), "no-store") || !strings.Contains(res.Header.Get("Content-Disposition"), "attachment") {
				t.Errorf("owner private download or headers invalid: %d %v", res.StatusCode, res.Header)
			}
			var audits int
			if err := testApp.db.QueryRow(`SELECT count(*) FROM audit_log WHERE action='admin.file.view' AND target=$1`, id).Scan(&audits); err != nil || audits != 1 {
				t.Errorf("owner read not audited: %d %v", audits, err)
			}
			// Privileged file access stays in the authenticated web panel, not bearer links.
			if code, _ := owner.do("POST", path+"/link", nil); code != 404 {
				t.Errorf("owner minted an unbound privileged link: %d", code)
			}
			owner.must("POST", "/v1/admin/pin/lock", nil)
			if got := owner.status(path); got != 404 {
				t.Errorf("locked owner read private file: %d", got)
			}
			owner.must("POST", "/v1/admin/pin/unlock", map[string]any{"pin": testPin})
			if _, err := testApp.db.Exec(`UPDATE sessions SET admin_unlocked_until=now()-interval '1 second' WHERE user_id=(SELECT id FROM users WHERE public_id=$1)`, oid); err != nil {
				t.Fatal(err)
			}
			if got := owner.status(path); got != 404 {
				t.Errorf("expired unlock read private file: %d", got)
			}
			owner.must("POST", "/v1/admin/pin/unlock", map[string]any{"pin": testPin})
			if _, err := testApp.db.Exec(`UPDATE sessions SET revoked_at=now() WHERE user_id=(SELECT id FROM users WHERE public_id=$1)`, oid); err != nil {
				t.Fatal(err)
			}
			if got := owner.status(path); got != 401 {
				t.Errorf("revoked session read private file: %d", got)
			}
		})
	}
}

func TestAdminPrivateFilesLegacyLinksCannotCarryPrivilege(t *testing.T) {
	_, client := setup(t)
	testApp.cfg.OwnerPhones = []string{"+919999900001"}
	owner, customer, anon := client("owner"), client("customer"), client("anon")
	oid := owner.login("+919999900001", 12.91, 77.64, "Owner")
	customer.login("+919876558003", 12.91, 77.64, "Customer")
	_, file := customer.uploadRaw("?kind=pdf", fakePDF)
	id := file["id"].(string)
	var uid int64
	if err := testApp.db.QueryRow(`SELECT id FROM users WHERE public_id=$1`, oid).Scan(&uid); err != nil {
		t.Fatal(err)
	}
	exp := time.Now().Add(fileLinkTTL).Unix()
	legacy := fmt.Sprintf("/v1/uploads/%s?k=%d.%d.%s", id, uid, exp, testApp.fileLinkSig(id, uid, exp))
	if got := anon.status(legacy); got != 404 {
		t.Fatalf("legacy signed owner link bypassed live session/unlock: %d", got)
	}
}

func TestAdminPrivateFilesPreserveOrdinaryStaffAccess(t *testing.T) {
	_, client := setup(t)
	staff, customer, anon := client("staff"), client("customer"), client("anon")
	sid := staff.login("+919999900001", 12.91, 77.64, "Staff")
	customer.login("+919876558004", 12.91, 77.64, "Customer")
	if _, err := testApp.db.Exec(`UPDATE users SET admin_scope='support' WHERE public_id=$1`, sid); err != nil {
		t.Fatal(err)
	}
	post := customer.must("POST", "/v1/posts", map[string]any{"kind": "rent", "title": "Drill", "price": 100, "dur": "1 day"})["id"].(string)
	staff.must("POST", "/v1/posts/"+post+"/messages", map[string]any{"body": "I can help"})
	_, file := customer.uploadRaw("?kind=pdf", fakePDF)
	id := file["id"].(string)
	customer.must("POST", "/v1/posts/"+post+"/messages", map[string]any{"with": sid, "att": id})
	staff.must("POST", "/v1/admin/pin/lock", nil)
	res, body := staff.get("/v1/uploads/"+id, nil)
	if res.StatusCode != 200 || !bytes.Equal(body, fakePDF) || !strings.Contains(res.Header.Get("Cache-Control"), "no-store") {
		t.Fatal("ordinary participant access or private caching changed")
	}
	link := staff.must("POST", "/v1/uploads/"+id+"/link", nil)["url"].(string)
	if got := anon.status(link); got != 200 {
		t.Fatalf("ordinary external PDF viewer broken: %d", got)
	}
	_, voice := staff.uploadRaw("?kind=voice&dur=7", fakeVoice)
	res, body = staff.get("/v1/uploads/"+voice["id"].(string), map[string]string{"Range": "bytes=0-3"})
	if res.StatusCode != http.StatusPartialContent || len(body) != 4 {
		t.Fatal("uploader audio range access broken")
	}
	photo := customer.uploadPNG()
	if _, err := testApp.db.Exec(`UPDATE uploads SET public=true WHERE id=$1`, photo); err != nil {
		t.Fatal(err)
	}
	res, _ = staff.get("/v1/uploads/"+photo, nil)
	if res.StatusCode != 200 || !strings.Contains(res.Header.Get("Cache-Control"), "immutable") {
		t.Fatal("public listing image access/cache broken")
	}
}

func TestAdminPrivateFilesAuditFailureWithholdsBytes(t *testing.T) {
	_, client := setup(t)
	testApp.cfg.OwnerPhones = []string{"+919999900001"}
	owner, customer := client("owner"), client("customer")
	owner.login("+919999900001", 12.91, 77.64, "Owner")
	customer.login("+919876558005", 12.91, 77.64, "Customer")
	_, file := customer.uploadRaw("?kind=pdf", fakePDF)
	if _, err := testApp.db.Exec(`CREATE FUNCTION fail_file_audit() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'test audit unavailable'; END $$; CREATE TRIGGER fail_file_audit BEFORE INSERT ON audit_log FOR EACH ROW EXECUTE FUNCTION fail_file_audit()`); err != nil {
		t.Fatal(err)
	}
	res, body := owner.get("/v1/uploads/"+file["id"].(string), nil)
	if res.StatusCode != 500 || bytes.Contains(body, fakePDF) {
		t.Fatalf("audit failure disclosed private bytes: %d", res.StatusCode)
	}
	if got := customer.status("/v1/uploads/" + file["id"].(string)); got != 200 {
		t.Fatalf("audit failure blocked ordinary uploader: %d", got)
	}
}
