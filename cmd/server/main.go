package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"log"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"
	_ "modernc.org/sqlite"
)

const schema = `
CREATE TABLE IF NOT EXISTS admin (
    id INTEGER PRIMARY KEY CHECK (id=1), password_hash BLOB NOT NULL
);
CREATE TABLE IF NOT EXISTS resources (
    slug TEXT PRIMARY KEY, name TEXT NOT NULL, token_hash BLOB
);
CREATE TABLE IF NOT EXISTS releases (
    resource TEXT NOT NULL REFERENCES resources(slug),
    version TEXT NOT NULL, sequence INTEGER NOT NULL CHECK(sequence>0),
    revoked_at TEXT,
    PRIMARY KEY(resource, version), UNIQUE(resource, sequence)
);
CREATE TABLE IF NOT EXISTS variants (
    resource TEXT NOT NULL, version TEXT NOT NULL, variant TEXT NOT NULL,
    download_url TEXT NOT NULL, blockmap_url TEXT NOT NULL DEFAULT '',
    size INTEGER, sha256 TEXT NOT NULL DEFAULT '',
    published_at TEXT NOT NULL, revoked_at TEXT,
    PRIMARY KEY(resource, version, variant),
    FOREIGN KEY(resource, version) REFERENCES releases(resource, version)
);`

type server struct {
	db       *sql.DB
	secure   bool
	mu       sync.Mutex
	sessions map[[32]byte]time.Time
}

func openStore(path, password string) (*sql.DB, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(absolute), 0700); err != nil {
		return nil, err
	}
	source := url.URL{Scheme: "file", Path: filepath.ToSlash(absolute), RawQuery: "_pragma=busy_timeout(5000)&_pragma=foreign_keys(ON)&_txlock=immediate"}
	db, err := sql.Open("sqlite", source.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if err := initialize(db, password); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

func migrate(tx *sql.Tx) error {
	var legacy bool
	if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM pragma_table_info('releases') WHERE name='download_url')`).Scan(&legacy); err != nil {
		return err
	}
	if !legacy {
		_, err := tx.Exec(schema)
		return err
	}
	for _, column := range []struct{ name, definition string }{
		{"blockmap_url", "TEXT NOT NULL DEFAULT ''"},
		{"size", "INTEGER"},
		{"sha256", "TEXT NOT NULL DEFAULT ''"},
	} {
		var present bool
		if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM pragma_table_info('releases') WHERE name=?)`, column.name).Scan(&present); err != nil {
			return err
		}
		if !present {
			if _, err := tx.Exec("ALTER TABLE releases ADD COLUMN " + column.name + " " + column.definition); err != nil {
				return err
			}
		}
	}
	if _, err := tx.Exec(`ALTER TABLE releases RENAME TO legacy_releases`); err != nil {
		return err
	}
	if _, err := tx.Exec(schema); err != nil {
		return err
	}
	_, err := tx.Exec(`INSERT INTO releases(resource,version,sequence,revoked_at)
		SELECT resource,version,sequence,revoked_at FROM legacy_releases;
		INSERT INTO variants(resource,version,variant,download_url,blockmap_url,size,sha256,published_at,revoked_at)
		SELECT resource,version,'default',download_url,blockmap_url,size,sha256,published_at,revoked_at FROM legacy_releases;
		DROP TABLE legacy_releases`)
	return err
}

func initialize(db *sql.DB, password string) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := migrate(tx); err != nil {
		return err
	}
	var exists bool
	if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM admin)").Scan(&exists); err != nil {
		return err
	}
	if exists {
		return tx.Commit()
	}
	if len(password) < 16 || len(password) > 72 {
		return errors.New("首次运行需要设置 ADMIN_PASSWORD（16 至 72 字节）")
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	if _, err = tx.Exec("INSERT INTO admin VALUES (1,?)", hash); err != nil {
		return err
	}
	return tx.Commit()
}

func env(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

func adminPassword() (string, error) {
	path := os.Getenv("ADMIN_PASSWORD_FILE")
	if path == "" {
		return os.Getenv("ADMIN_PASSWORD"), nil
	}
	if os.Getenv("ADMIN_PASSWORD") != "" {
		return "", errors.New("ADMIN_PASSWORD 和 ADMIN_PASSWORD_FILE 只能设置一个")
	}
	value, err := os.ReadFile(path)
	return strings.TrimRight(string(value), "\r\n"), err
}

func main() {
	password, err := adminPassword()
	if err != nil {
		log.Fatal(err)
	}
	db, err := openStore(env("DATABASE_PATH", "data/release.db"), password)
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()
	os.Unsetenv("ADMIN_PASSWORD")
	app := &server{db: db, secure: os.Getenv("COOKIE_SECURE") == "true"}
	srv := http.Server{Addr: env("LISTEN_ADDR", "127.0.0.1:8080"), Handler: app.routes(), ReadTimeout: 10 * time.Second, WriteTimeout: 20 * time.Second, IdleTimeout: 60 * time.Second}
	log.Printf("ov-release %s", srv.Addr)
	if err := srv.ListenAndServe(); err != nil {
		log.Print(err)
		os.Exit(1)
	}
}

func (app *server) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/auth/login", app.login)
	mux.HandleFunc("POST /api/auth/logout", app.logout)
	mux.HandleFunc("GET /api/admin/resources", app.admin(app.listResources))
	mux.HandleFunc("POST /api/admin/resources", app.admin(app.createResource))
	mux.HandleFunc("POST /api/admin/resources/{resource}/token", app.admin(app.token))
	mux.HandleFunc("DELETE /api/admin/resources/{resource}/token", app.admin(app.token))
	mux.HandleFunc("GET /api/admin/resources/{resource}/releases", app.admin(app.history))
	mux.HandleFunc("POST /api/admin/resources/{resource}/releases", app.admin(app.publish(false)))
	mux.HandleFunc("POST /api/admin/resources/{resource}/releases/{version}/revoke", app.admin(app.revoke))
	mux.HandleFunc("POST /api/admin/resources/{resource}/releases/{version}/variants/{variant}/revoke", app.admin(app.revoke))
	mux.HandleFunc("POST /api/v1/resources/{resource}/releases", app.publish(true))
	mux.HandleFunc("GET /api/v1/resources/{resource}/latest", app.latest)
	mux.HandleFunc("GET /api/v1/resources/{resource}/download/{version}", app.redirect(false))
	mux.HandleFunc("GET /api/v1/resources/{resource}/blockmap/{version}", app.redirect(true))
	mux.HandleFunc("GET /r/{resource}/latest", app.manifest)
	mux.HandleFunc("GET /r/{resource}/versions/{version}", app.manifest)
	mux.HandleFunc("GET /r/{resource}/download/{version}", app.redirect(false))
	mux.HandleFunc("GET /r/{resource}/blockmap/{version}", app.redirect(true))
	files := http.FileServer(http.Dir("web/dist"))
	mux.Handle("GET /{$}", files)
	mux.Handle("GET /assets/", files)
	protected := http.NewCrossOriginProtection().Handler(mux)
	return http.HandlerFunc(func(out http.ResponseWriter, req *http.Request) {
		out.Header().Set("Cache-Control", "no-store")
		out.Header().Set("X-Content-Type-Options", "nosniff")
		out.Header().Set("Referrer-Policy", "no-referrer")
		out.Header().Set("Content-Security-Policy", "default-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		protected.ServeHTTP(out, req)
	})
}

func readJSON(out http.ResponseWriter, req *http.Request, dest any) bool {
	media, _, _ := mime.ParseMediaType(req.Header.Get("Content-Type"))
	decoder := json.NewDecoder(http.MaxBytesReader(out, req.Body, 16<<10))
	decoder.DisallowUnknownFields()
	if media != "application/json" || decoder.Decode(dest) != nil || decoder.Decode(new(any)) != io.EOF {
		fail(out, 400, "请提交有效的 JSON 数据")
		return false
	}
	return true
}

func respond(out http.ResponseWriter, code int, data any) {
	out.Header().Set("Content-Type", "application/json; charset=utf-8")
	out.WriteHeader(code)
	json.NewEncoder(out).Encode(data)
}

func fail(out http.ResponseWriter, code int, message string) {
	respond(out, code, map[string]string{"error": message})
}

func dbError(out http.ResponseWriter, err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, sql.ErrNoRows) {
		fail(out, 404, "资源或可用版本不存在")
	} else {
		fail(out, 500, "数据操作失败")
	}
	return true
}
