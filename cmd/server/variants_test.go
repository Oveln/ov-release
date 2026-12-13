package main

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestMigrateVariants(test *testing.T) {
	path := filepath.Join(test.TempDir(), "legacy.db")
	password, _ := newSecret()
	var token string
	test.Run("prepare", func(test *testing.T) {
		suite := start(test, path, password)
		token, _ = suite.setup(password)
	})
	db, err := openStore(path, "")
	if err != nil {
		test.Fatal(err)
	}
	defer db.Close()
	digest := strings.Repeat("ab", 32)
	if _, err := db.Exec(`DROP TABLE variants; DROP TABLE releases;
		CREATE TABLE releases(resource TEXT,version TEXT,sequence INTEGER,download_url TEXT,blockmap_url TEXT,
			size INTEGER,sha256 TEXT,published_at TEXT,revoked_at TEXT,PRIMARY KEY(resource,version),UNIQUE(resource,sequence));
		INSERT INTO releases VALUES('config','r1',1,'https://example.org/a','https://example.org/b',0,?,'2026-01-02T00:00:00Z',NULL),
		('config','r2',2,'https://example.org/c','',NULL,'','2026-01-03T00:00:00Z','2026-01-04T00:00:00Z'),
		('orphan','r3',3,'https://example.org/d','',NULL,'','2026-01-05T00:00:00Z',NULL)`, digest); err != nil {
		test.Fatal(err)
	}
	if err := initialize(db, ""); err == nil {
		test.Fatal("migration accepted orphan")
	}
	var count int
	if err := db.QueryRow(`SELECT count(download_url) FROM releases`).Scan(&count); err != nil || count != 3 {
		test.Fatal("rollback lost old records", err, count)
	}
	if _, err := db.Exec(`DELETE FROM releases WHERE resource='orphan'`); err != nil {
		test.Fatal(err)
	}
	if err := initialize(db, ""); err != nil {
		test.Fatal(err)
	}
	var revokedAt string
	if err := db.QueryRow(`SELECT revoked_at FROM releases WHERE version='r2'`).Scan(&revokedAt); err != nil || revokedAt != "2026-01-04T00:00:00Z" {
		test.Fatal(err, revokedAt)
	}
	suite := start(test, path, "")
	suite.latest("config", "r1")
	suite.download("config", "r2", "")
	size := int64(0)
	input := publication{Version: "r1", Sequence: 1, DownloadURL: "https://example.org/a", BlockmapURL: "https://example.org/b", Size: &size, SHA256: digest}
	result := suite.call(suite.public, "POST", configPath, token, input, 200)
	if result["published_at"] != "2026-01-02T00:00:00Z" || result["variant"] != "default" {
		test.Fatal(result)
	}
	input.Variant = "mac-arm64"
	suite.call(suite.public, "POST", configPath, token, input, 201)
	input.Version, input.Sequence = "r2", 2
	suite.call(suite.public, "POST", configPath, token, input, 409)
}

func TestVariantLifecycle(test *testing.T) {
	password, _ := newSecret()
	suite := start(test, filepath.Join(test.TempDir(), "test.db"), password)
	token, other := suite.setup(password)
	const latest = "/r/config/latest"
	const pinned = "/r/config/versions/r2%2Bbeta"
	const windows = "?variant=windows-x64"
	const linux = "?variant=Linux%2Bmusl"
	const revoke = adminPath + "/config/releases/r2%2Bbeta"
	input := publication{Version: "r2+beta", Sequence: 2, Variant: "windows-x64", DownloadURL: "https://example.org/windows"}
	for _, value := range []any{"", nil, 42, ".", "a/b", "a b", strings.Repeat("x", 65)} {
		suite.call(suite.public, "POST", configPath, token, map[string]any{"version": "r1", "sequence": 1, "download_url": input.DownloadURL, "variant": value}, 400)
	}
	suite.call(suite.public, "POST", configPath, other, input, 401)
	suite.call(suite.public, "POST", configPath, token, input, 201)
	suite.call(suite.public, "POST", datasetPath, other, input, 201)
	suite.readManifest(latest, "", 404)
	suite.download("config", "r2+beta", "")
	win, winTag := suite.readManifest(latest+windows, "", 200)
	if win["variant"] != "windows-x64" || win["blockmap"] != nil {
		test.Fatal(win)
	}
	suite.checkRedirect(win["download"].(map[string]any)["url"].(string), input.DownloadURL)
	for _, conflict := range []publication{
		{Version: input.Version, Sequence: 3, Variant: "linux", DownloadURL: input.DownloadURL},
		{Version: "r3", Sequence: 2, Variant: "linux", DownloadURL: input.DownloadURL},
	} {
		suite.call(suite.public, "POST", configPath, token, conflict, 409)
	}
	size := int64(10)
	alt := publication{Version: input.Version, Sequence: 2, Variant: "Linux+musl", DownloadURL: "https://example.org/linux", BlockmapURL: "https://example.org/blocks", Size: &size, SHA256: strings.Repeat("a", 64)}
	created := suite.call(suite.public, "POST", configPath, token, alt, 201)
	manifest, tag := suite.readManifest(latest+linux, winTag, 200)
	if tag == winTag || !reflect.DeepEqual(manifest, map[string]any{
		"variant": "Linux+musl", "version": alt.Version, "published_at": created["published_at"],
		"download": map[string]any{"url": "/r/config/download/r2%2Bbeta" + linux, "size": float64(size), "sha256": alt.SHA256},
		"blockmap": map[string]any{"url": "/r/config/blockmap/r2%2Bbeta" + linux},
	}) {
		test.Fatal(manifest)
	}
	suite.readManifest(pinned+linux, tag, 304)
	suite.readManifest(latest+windows, winTag, 304)
	suite.redirect("config", "blockmap", "r2%2Bbeta"+linux, alt.BlockmapURL)
	suite.redirect("config", "blockmap", "r2%2Bbeta"+windows, "")
	suite.download("config", "r2%2Bbeta"+linux, alt.DownloadURL)
	suite.readManifest("/r/dataset/latest"+linux, tag, 404)
	base := publication{Version: input.Version, Sequence: 2, DownloadURL: "https://example.org/default"}
	suite.call(suite.public, "POST", configPath, token, base, 201)
	_, baseTag := suite.readManifest(latest, "", 200)
	suite.readManifest(latest+"?variant=default", baseTag, 304)
	for _, suffix := range []string{"?variant=", "?variant=default&variant=other", "?variant=%ff", "?variant=missing", "?variant=linux%2Bmusl"} {
		suite.readManifest(latest+suffix, baseTag, 404)
		suite.download("config", "r2%2Bbeta"+suffix, "")
	}
	old := publication{Version: "r99", Sequence: 1, Variant: input.Variant, DownloadURL: "https://example.org/old"}
	suite.call(suite.public, "POST", configPath, token, old, 201)
	suite.readManifest(latest+windows, winTag, 304)
	suite.call(suite.public, "POST", revoke+"/variants/windows-x64/revoke", token, nil, 401)
	suite.call(suite.admin, "POST", revoke+"/variants/windows-x64/revoke", "", nil, 200)
	suite.readManifest(pinned+windows, winTag, 404)
	suite.download("config", "r2%2Bbeta"+windows, "")
	fallback, _ := suite.readManifest(latest+windows, winTag, 200)
	if fallback["version"] != old.Version {
		test.Fatal(fallback)
	}
	suite.call(suite.public, "POST", configPath, token, input, 409)
	suite.readManifest(latest+linux, tag, 304)
	suite.readManifest(latest, baseTag, 304)
	suite.call(suite.admin, "POST", revoke+"/revoke", "", nil, 200)
	suite.readManifest(latest+linux, tag, 404)
	suite.readManifest(latest, baseTag, 404)
	suite.redirect("config", "blockmap", "r2%2Bbeta"+linux, "")
	suite.download("dataset", "r2%2Bbeta"+windows, input.DownloadURL)
	alt.Variant = "new"
	suite.call(suite.public, "POST", configPath, token, alt, 409)
}
