package main

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
)

// The load test seeds thousands of users and deletes every account whose phone starts with +9170. It must
// never reach a real database by accident, for example through a DATABASE_URL left in the shell.

// checkTarget refuses a database that is not on this machine unless the caller says so on purpose.
func checkTarget(dbURL string, allowRemote bool) error {
	if strings.TrimSpace(dbURL) == "" {
		return errors.New("no database given: pass -db with a disposable local database")
	}
	u, err := url.Parse(dbURL)
	if err != nil || u.Hostname() == "" {
		return errors.New("-db must be a postgres:// URL")
	}
	switch host := strings.ToLower(u.Hostname()); host {
	case "localhost", "127.0.0.1", "::1":
		return nil
	default:
		if allowRemote {
			return nil
		}
		return fmt.Errorf("refusing to load-test the database on %q: it is not on this machine. "+
			"The load test DELETES users. Use a disposable local database, or pass -allow-remote-db if this one is disposable", host)
	}
}
