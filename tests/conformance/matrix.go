package conformance

import (
	"context"
	"crypto"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
)

// Matrix requires an explicitly owned disposable local cluster. It never starts,
// stops, discovers or signals PostgreSQL; scripts/conformance.py owns that lifecycle.
func Matrix(ctx context.Context, root, dsn string) ([]Report, error) {
	return runProfiles(ctx, root, dsn, Profiles, Run)
}

// Serve allocates one owned profile and stops its host before dropping its database.
func Serve(ctx context.Context, root, dsn, profile string, ready func(Config)) error {
	if !slices.Contains(Profiles, profile) {
		return errors.New("unknown profile")
	}
	_, err := runProfiles(ctx, root, dsn, []string{profile}, func(ctx context.Context, c Config) Report { ready(c); <-ctx.Done(); return Report{Passed: true} })
	return err
}

func runProfiles(ctx context.Context, root, dsn string, profiles []string, execute func(context.Context, Config) Report) (reports []Report, err error) {
	u, e := url.Parse(dsn)
	pgdata := os.Getenv("CAX_CONFORMANCE_PGDATA")
	if e != nil || u.Scheme != "postgres" || u.Path != "/postgres" || net.ParseIP(u.Hostname()) == nil || !net.ParseIP(u.Hostname()).IsLoopback() || pgdata == "" || filepath.Dir(filepath.Clean(root)) != filepath.Dir(filepath.Clean(pgdata)) {
		return nil, errors.New("owned disposable PostgreSQL configuration required")
	}
	admin, e := pgx.Connect(ctx, dsn)
	if e != nil {
		return nil, errors.New("owned database unavailable")
	}
	defer admin.Close(context.Background())
	var data string
	if e = admin.QueryRow(ctx, "SHOW data_directory").Scan(&data); e != nil || filepath.Clean(data) != filepath.Clean(pgdata) {
		return nil, errors.New("owned database directory mismatch")
	}
	info, e := os.Lstat(pgdata)
	if e != nil || !info.IsDir() || info.Mode().Perm() != 0700 {
		return nil, errors.New("unsafe owned database directory")
	}
	if e = os.Mkdir(root, 0700); e != nil {
		return nil, e
	}
	fingerprints := map[string]bool{}
	for _, profile := range profiles {
		report, e := runProfile(ctx, admin, u, root, profile, fingerprints, execute)
		if e != nil {
			return reports, e
		}
		reports = append(reports, report)
	}
	return reports, nil
}
func runProfile(ctx context.Context, admin *pgx.Conn, base *url.URL, root, profile string, fingerprints map[string]bool, execute func(context.Context, Config) Report) (report Report, err error) {
	name := "cax_kit_" + strings.ToLower(token()[:20])
	owner := name + "_owner"
	mark := "cax-conformance:" + token()
	password := token()
	createdRole, createdDB := false, false
	defer func() {
		cleanup := context.Background()
		if createdDB {
			var comment, dbOwner string
			e := admin.QueryRow(cleanup, "SELECT COALESCE(shobj_description(oid,'pg_database'),''),pg_get_userbyid(datdba) FROM pg_database WHERE datname=$1", name).Scan(&comment, &dbOwner)
			if e != nil || comment != mark || dbOwner != owner {
				err = errors.New("owned database cleanup identity unresolved")
				return
			}
			if _, e = admin.Exec(cleanup, "DROP DATABASE "+pgx.Identifier{name}.Sanitize()); e != nil {
				err = errors.New("owned database cleanup unresolved")
				return
			}
		}
		if createdRole {
			if _, e := admin.Exec(cleanup, "DROP ROLE "+pgx.Identifier{owner}.Sanitize()); e != nil {
				err = errors.New("owned database role cleanup unresolved")
			}
		}
	}()
	if _, err = admin.Exec(ctx, "CREATE ROLE "+pgx.Identifier{owner}.Sanitize()+" LOGIN PASSWORD '"+password+"'"); err != nil {
		return report, errors.New("synthetic role creation failed")
	}
	createdRole = true
	if _, err = admin.Exec(ctx, "GRANT pg_read_all_settings TO "+pgx.Identifier{owner}.Sanitize()); err != nil {
		return report, errors.New("synthetic role ownership inspection unavailable")
	}
	if _, err = admin.Exec(ctx, "CREATE DATABASE "+pgx.Identifier{name}.Sanitize()+" OWNER "+pgx.Identifier{owner}.Sanitize()); err != nil {
		return report, errors.New("synthetic database creation failed")
	}
	createdDB = true
	if _, err = admin.Exec(ctx, "COMMENT ON DATABASE "+pgx.Identifier{name}.Sanitize()+" IS '"+mark+"'"); err != nil {
		return report, errors.New("synthetic database ownership marker failed")
	}
	u := *base
	u.Path = "/" + name
	u.User = url.UserPassword(owner, password)
	h, e := StartHost(ctx, filepath.Join(root, profile), u.String(), profile)
	if e != nil {
		return report, errors.New("synthetic host startup failed")
	}
	defer h.Close() // executes before database cleanup
	for _, key := range []interface {
		Thumbprint(crypto.Hash) ([]byte, error)
	}{&h.Config.Signing, &h.Config.Encryption} {
		fp, e := key.Thumbprint(crypto.SHA256)
		if e != nil || fingerprints[string(fp)] {
			return report, errors.New("profile keys are not independent")
		}
		fingerprints[string(fp)] = true
	}
	c, e := LoadConfig(filepath.Join(root, profile, "config.json"))
	if e != nil {
		return report, e
	}
	report = execute(ctx, c)
	// No private config, subject, key, assertion, DSN, cookie or event handle is reported.
	report.Cases = append(report.Cases, Case{Name: "independent-profile-keys-and-database", Status: "pass", Required: true})
	if len(report.Cases) == 0 {
		return report, fmt.Errorf("empty conformance run")
	}
	return report, nil
}
