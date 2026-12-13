package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

type fixture struct {
	*testing.T
	*httptest.Server
	admin  *http.Client
	public *http.Client
}

func start(test *testing.T, path, password string) fixture {
	test.Helper()
	db, err := openStore(path, password)
	if err != nil {
		test.Fatal(err)
	}
	instance := httptest.NewServer((&server{db: db}).routes())
	test.Cleanup(func() { instance.Close(); db.Close() })
	jar, _ := cookiejar.New(nil)
	stop := func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return fixture{test, instance, &http.Client{Jar: jar, CheckRedirect: stop}, &http.Client{CheckRedirect: stop}}
}

func (suite fixture) call(client *http.Client, method, path, token string, data any, status int) map[string]any {
	suite.Helper()
	payload, err := json.Marshal(data)
	if err != nil {
		suite.Fatal(err)
	}
	req, err := http.NewRequest(method, suite.URL+path, bytes.NewReader(payload))
	if err != nil {
		suite.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	response, err := client.Do(req)
	if err != nil {
		suite.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != status || response.Header.Get("Location") != "" {
		suite.Fatalf("%s %s: got %d want %d", method, path, response.StatusCode, status)
	}
	if status == 204 {
		return nil
	}
	var result map[string]any
	if err := json.NewDecoder(response.Body).Decode(&result); err != nil {
		suite.Fatal(err)
	}
	return result
}

func (suite fixture) download(slug, version, want string) {
	suite.Helper()
	suite.redirect(slug, "download", version, want)
}

func (suite fixture) redirect(slug, kind, version, want string) {
	suite.Helper()
	for _, prefix := range []string{"/api/v1/resources/", "/r/"} {
		suite.checkRedirect(prefix+slug+"/"+kind+"/"+version, want)
	}
}

func (suite fixture) checkRedirect(path, want string) {
	suite.Helper()
	response, err := suite.public.Get(suite.URL + path)
	if err != nil {
		suite.Fatal(err)
	}
	defer response.Body.Close()
	status := 301
	if want == "" {
		status = 404
	}
	body, err := io.ReadAll(response.Body)
	if err != nil || response.StatusCode != status || response.Header.Get("Location") != want || response.Header.Get("Cache-Control") != "no-store" || status == 301 && len(body) != 0 {
		suite.Fatalf("%s: status=%d location=%q cache=%q", path, response.StatusCode, response.Header.Get("Location"), response.Header.Get("Cache-Control"))
	}
}

func (suite fixture) latest(slug, want string) {
	suite.Helper()
	status := 200
	if want == "" {
		status = 404
	}
	result := suite.call(suite.public, "GET", "/api/v1/resources/"+slug+"/latest", "", nil, status)
	if want != "" && (len(result) != 1 || result["version"] != want) {
		suite.Fatalf("latest %s: %v", slug, result)
	}
}

const adminPath = "/api/admin/resources"
const configPath = "/api/v1/resources/config/releases"
const datasetPath = "/api/v1/resources/dataset/releases"

func (suite fixture) setup(password string) (string, string) {
	suite.Helper()
	suite.call(suite.admin, "POST", "/api/auth/login", "", map[string]string{"username": "admin", "password": password}, 200)
	create := func(slug, name string) string {
		suite.call(suite.admin, "POST", adminPath, "", map[string]string{"slug": slug, "name": name}, 201)
		return suite.call(suite.admin, "POST", adminPath+"/"+slug+"/token", "", nil, 200)["token"].(string)
	}
	return create("config", "配置文件"), create("dataset", "数据集")
}

func TestAdminPasswordFile(test *testing.T) {
	path := filepath.Join(test.TempDir(), "password")
	test.Setenv("ADMIN_PASSWORD_FILE", path)
	test.Setenv("ADMIN_PASSWORD", "")
	if _, err := adminPassword(); err == nil {
		test.Fatal("missing file accepted")
	}
	password, _ := newSecret()
	if err := os.WriteFile(path, []byte(password+"\r\n"), 0600); err != nil {
		test.Fatal(err)
	}
	if actual, err := adminPassword(); err != nil || actual != password {
		test.Fatal("failed to load password file")
	}
	test.Setenv("ADMIN_PASSWORD", password)
	if _, err := adminPassword(); err == nil {
		test.Fatal("conflicting sources accepted")
	}
	test.Setenv("ADMIN_PASSWORD_FILE", "")
	if actual, err := adminPassword(); err != nil || actual != password {
		test.Fatal("failed to load password from environment")
	}
}

func TestExistingReleasesWithoutBlockmap(test *testing.T) {
	path := filepath.Join(test.TempDir(), "legacy.db")
	password, _ := newSecret()
	db, err := openStore(path, password)
	if err != nil {
		test.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`DROP TABLE variants; DROP TABLE releases;
		CREATE TABLE releases(resource TEXT,version TEXT,sequence INTEGER,download_url TEXT,published_at TEXT,revoked_at TEXT);
		INSERT INTO resources(slug,name) VALUES('config','配置文件');
		INSERT INTO releases(resource,version,sequence,download_url,published_at)
		VALUES('config','r1',1,'https://example.org/legacy','2026-12-01T00:00:00Z')`); err != nil {
		test.Fatal(err)
	}
	if err := db.Close(); err != nil {
		test.Fatal(err)
	}
	suite := start(test, path, "")
	suite.latest("config", "r1")
	suite.download("config", "r1", "https://example.org/legacy")
	suite.redirect("config", "blockmap", "r1", "")
	result := suite.call(suite.public, "GET", "/r/config/latest", "", nil, 200)
	if len(result) != 4 || result["variant"] != "default" || result["published_at"] != "2026-12-01T00:00:00Z" || len(result["download"].(map[string]any)) != 1 {
		test.Fatal(result)
	}
}

func TestResourcesAndRestart(test *testing.T) {
	path := filepath.Join(test.TempDir(), "test.db")
	if db, err := openStore(path, ""); err == nil {
		db.Close()
		test.Fatal("missing password accepted")
	}
	password, _ := newSecret()
	first := publication{Version: "2026-12-14", DownloadURL: "https://example.org/config?key=abc%2B1&x=2&x=3", Sequence: 20, BlockmapURL: "https://example.org/map?format=blocks&v=2%2B3"}
	next := publication{Version: "v1.2.3+build.4", DownloadURL: "https://example.org/new", Sequence: 30, BlockmapURL: "https://example.org/new-map"}
	late := publication{Version: "r88", DownloadURL: "https://example.org/old", Sequence: 10}
	dataset := publication{Version: first.Version, DownloadURL: "https://example.org/dataset", Sequence: 1}
	var configToken, datasetToken string
	test.Run("publish", func(test *testing.T) {
		suite := start(test, path, password)
		configToken, datasetToken = suite.setup(password)
		suite.latest("config", "")
		suite.latest("missing", "")
		suite.download("missing", first.Version, "")
		original := suite.call(suite.public, "POST", configPath, configToken, first, 201)
		suite.latest("config", first.Version)
		suite.latest("dataset", "")
		suite.download("dataset", first.Version, "")
		suite.call(suite.public, "POST", datasetPath, datasetToken, dataset, 201)
		suite.call(suite.admin, "POST", adminPath+"/config/releases", "", next, 201)
		suite.call(suite.public, "POST", configPath, configToken, late, 201)
		replay := suite.call(suite.public, "POST", configPath, configToken, first, 200)
		if original["published_at"] != replay["published_at"] {
			test.Fatal("replay changed published_at")
		}
		suite.latest("config", next.Version)
		suite.latest("dataset", first.Version)
		suite.download("config", first.Version, first.DownloadURL)
		suite.download("config", "v1.2.3%2Bbuild.4", next.DownloadURL)
		suite.download("dataset", first.Version, dataset.DownloadURL)
		suite.redirect("config", "blockmap", first.Version, first.BlockmapURL)
		suite.redirect("config", "blockmap", "v1.2.3%2Bbuild.4", next.BlockmapURL)
		suite.redirect("dataset", "blockmap", first.Version, "")
		suite.redirect("config", "blockmap", "missing", "")
		suite.redirect("missing", "blockmap", first.Version, "")
		suite.download("config", "absent", "")
		for _, conflict := range []publication{
			{Version: first.Version, DownloadURL: next.DownloadURL, Sequence: 20, BlockmapURL: first.BlockmapURL},
			{Version: first.Version, DownloadURL: first.DownloadURL, Sequence: 21, BlockmapURL: first.BlockmapURL},
			{Version: "r99", DownloadURL: first.DownloadURL, Sequence: 20},
			{Version: first.Version, DownloadURL: first.DownloadURL, Sequence: 20},
		} {
			suite.call(suite.public, "POST", configPath, configToken, conflict, 409)
		}
		suite.call(suite.admin, "POST", adminPath+"/config/releases/v1.2.3%2Bbuild.4/revoke", "", nil, 200)
		suite.download("config", next.Version, "")
		suite.redirect("config", "blockmap", next.Version, "")
		suite.latest("config", first.Version)
		suite.call(suite.public, "POST", configPath, configToken, next, 409)
	})
	if test.Failed() {
		return
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		test.Fatal(err)
	}
	for _, value := range []string{password, configToken, datasetToken} {
		if bytes.Contains(raw, []byte(value)) {
			test.Fatal("plaintext stored")
		}
	}
	suite := start(test, path, "")
	suite.latest("config", first.Version)
	suite.download("config", first.Version, first.DownloadURL)
	suite.redirect("config", "blockmap", first.Version, first.BlockmapURL)
	suite.download("config", next.Version, "")
	suite.call(suite.public, "POST", configPath, configToken, first, 200)
	suite.call(suite.admin, "POST", "/api/auth/login", "", map[string]string{"username": "admin", "password": password}, 200)
	for _, item := range []publication{first, late} {
		suite.call(suite.admin, "POST", adminPath+"/config/releases/"+item.Version+"/revoke", "", nil, 200)
		suite.download("config", item.Version, "")
		suite.redirect("config", "blockmap", item.Version, "")
	}
	suite.latest("config", "")
	suite.download("dataset", first.Version, dataset.DownloadURL)
	suite.call(suite.admin, "POST", adminPath+"/dataset/releases/"+first.Version+"/revoke", "", nil, 200)
	suite.latest("dataset", "")
	suite.download("dataset", first.Version, "")
}

func TestPermissionsAndValidation(test *testing.T) {
	password, _ := newSecret()
	suite := start(test, filepath.Join(test.TempDir(), "test.db"), password)
	suite.call(suite.admin, "POST", "/api/auth/login", "", map[string]string{"username": "admin", "password": "wrong"}, 401)
	token, other := suite.setup(password)
	valid := publication{Version: "r1", DownloadURL: "https://example.org/a", Sequence: 1}
	suite.call(suite.public, "POST", configPath, "", valid, 401)
	suite.call(suite.admin, "POST", configPath, other, valid, 401)
	suite.call(suite.public, "POST", datasetPath, token, valid, 401)
	suite.call(suite.public, "POST", adminPath+"/config/releases/r1/revoke", token, nil, 401)
	for _, address := range []string{"http://example.org", "https://user:pw@example.org", "https:///a", "https://:8080", "https://example.org/\n"} {
		suite.call(suite.public, "POST", configPath, token, publication{Version: "r1", DownloadURL: address, Sequence: 1}, 400)
		suite.call(suite.public, "POST", configPath, token, publication{Version: "r1", DownloadURL: valid.DownloadURL, Sequence: 1, BlockmapURL: address}, 400)
	}
	suite.call(suite.public, "POST", configPath, token, publication{Version: "bad/version", DownloadURL: valid.DownloadURL, Sequence: 1}, 400)
	suite.call(suite.public, "POST", configPath, token, publication{Version: "r1", DownloadURL: valid.DownloadURL}, 400)
	newToken := suite.call(suite.admin, "POST", adminPath+"/config/token", "", nil, 200)["token"].(string)
	suite.call(suite.public, "POST", configPath, token, valid, 401)
	suite.call(suite.public, "POST", configPath, newToken, valid, 201)
	suite.call(suite.admin, "DELETE", adminPath+"/config/token", "", nil, 200)
	suite.call(suite.public, "POST", configPath, newToken, valid, 401)
	suite.call(suite.admin, "POST", "/api/auth/logout", "", nil, 204)
	suite.call(suite.admin, "GET", adminPath, "", nil, 401)
}

func TestConcurrentReplay(test *testing.T) {
	password, _ := newSecret()
	suite := start(test, filepath.Join(test.TempDir(), "test.db"), password)
	token, _ := suite.setup(password)
	statuses := make(chan int, 24)
	for index := range 24 {
		go func() {
			variant := []variantName{"windows-x64", "linux-arm64", "default"}[index%3]
			data, _ := json.Marshal(publication{Version: "r1", Variant: variant, DownloadURL: fmt.Sprintf("https://example.org/%d", index%2), Sequence: 1})
			req, _ := http.NewRequest("POST", suite.URL+configPath, bytes.NewReader(data))
			req.Header.Set("Authorization", "Bearer "+token)
			req.Header.Set("Content-Type", "application/json")
			response, err := suite.public.Do(req)
			if err != nil {
				statuses <- 0
				return
			}
			response.Body.Close()
			statuses <- response.StatusCode
		}()
	}
	counts := map[int]int{}
	for range 24 {
		counts[<-statuses]++
	}
	if counts[201] != 3 || counts[200] != 9 || counts[409] != 12 {
		test.Fatal(counts)
	}
	test.Log(counts)
}
