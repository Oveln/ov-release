package main

import (
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func (suite fixture) readManifest(path, condition string, status int) (map[string]any, string) {
	suite.Helper()
	req, err := http.NewRequest("GET", suite.URL+path, nil)
	if err != nil {
		suite.Fatal(err)
	}
	if condition != "" {
		req.Header.Set("If-None-Match", condition)
	}
	response, err := suite.public.Do(req)
	if err != nil {
		suite.Fatal(err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil || response.StatusCode != status || response.Header.Get("Location") != "" {
		suite.Fatalf("%s: got %d %s, want %d, err=%v", path, response.StatusCode, body, status, err)
	}
	tag := response.Header.Get("ETag")
	cache := response.Header.Get("Cache-Control")
	if status == 404 {
		if tag != "" || cache != "no-store" {
			suite.Fatal(response.Header)
		}
		return nil, ""
	}
	if len(tag) < 3 || tag[0] != '"' || tag[len(tag)-1] != '"' || cache != "no-cache" {
		suite.Fatal(response.Header)
	}
	if status == 304 {
		if len(body) != 0 {
			suite.Fatal("304 with body")
		}
		return nil, tag
	}
	var result map[string]any
	if err := json.Unmarshal(body, &result); err != nil {
		suite.Fatal(err)
	}
	return result, tag
}

func TestManifestLifecycle(test *testing.T) {
	password, _ := newSecret()
	suite := start(test, filepath.Join(test.TempDir(), "test.db"), password)
	token, _ := suite.setup(password)
	const latest = "/r/config/latest"
	const pinned = "/r/config/versions/v2%2Bbuild.7"
	for _, path := range []string{latest, pinned, "/r/missing/latest", "/r/missing/versions/v2"} {
		suite.readManifest(path, "*", 404)
	}
	first := publication{Version: "r99", Sequence: 2, DownloadURL: "https://cdn.example.org/first"}
	created := suite.call(suite.public, "POST", configPath, token, first, 201)
	original, oldTag := suite.readManifest(latest, "", 200)
	if !reflect.DeepEqual(original, map[string]any{
		"variant": "default",
		"version": first.Version, "published_at": created["published_at"],
		"download": map[string]any{"url": "/r/config/download/r99"},
	}) {
		test.Fatal(original)
	}
	size := int64(0)
	next := publication{Version: "v2+build.7", Sequence: 3, DownloadURL: "https://cdn.example.org/second",
		BlockmapURL: "https://cdn.example.org/blocks", Size: &size, SHA256: strings.Repeat("Ab", 32)}
	created = suite.call(suite.admin, "POST", adminPath+"/config/releases", "", next, 201)
	current, tag := suite.readManifest(latest, oldTag, 200)
	byVersion, pinnedTag := suite.readManifest(pinned, "", 200)
	if tag == oldTag || pinnedTag != tag || !reflect.DeepEqual(current, byVersion) || !reflect.DeepEqual(current, map[string]any{
		"variant": "default",
		"version": next.Version, "published_at": created["published_at"],
		"download": map[string]any{"url": "/r/config/download/v2%2Bbuild.7", "size": float64(0), "sha256": strings.ToLower(next.SHA256)},
		"blockmap": map[string]any{"url": "/r/config/blockmap/v2%2Bbuild.7"},
	}) {
		test.Fatal(current, byVersion, tag, pinnedTag)
	}
	suite.call(suite.public, "POST", configPath, token, publication{Version: "z9", Sequence: 1, DownloadURL: first.DownloadURL}, 201)
	suite.readManifest("/r/config/versions/r99", oldTag, 304)
	suite.readManifest("/r/dataset/versions/v2%2Bbuild.7", tag, 404)
	for _, path := range []string{latest, pinned} {
		suite.readManifest(path, `"abc,*,xyz"`, 200)
		for _, condition := range []string{tag, `"old", W/` + tag, "*"} {
			if _, received := suite.readManifest(path, condition, 304); received != tag {
				test.Fatal(received)
			}
		}
	}
	suite.call(suite.admin, "POST", adminPath+"/config/releases/v2%2Bbuild.7/revoke", "", nil, 200)
	suite.readManifest(pinned, tag, 404)
	fallback, fallbackTag := suite.readManifest(latest, tag, 200)
	if fallbackTag != oldTag || !reflect.DeepEqual(original, fallback) {
		test.Fatal(fallback, fallbackTag)
	}
	for _, version := range []string{"z9", "r99"} {
		suite.call(suite.admin, "POST", adminPath+"/config/releases/"+version+"/revoke", "", nil, 200)
	}
	suite.readManifest(latest, oldTag, 404)
}

func TestPublicationMetadata(test *testing.T) {
	password, _ := newSecret()
	suite := start(test, filepath.Join(test.TempDir(), "test.db"), password)
	token, _ := suite.setup(password)
	input := map[string]any{"version": "r1", "sequence": 1, "download_url": "https://cdn.example.org/full"}
	for _, bad := range []any{-1, 1.5, "1", maxSafeInteger + 1} {
		input["size"] = bad
		suite.call(suite.public, "POST", configPath, token, input, 400)
	}
	delete(input, "size")
	for _, bad := range []any{strings.Repeat("a", 63), strings.Repeat("a", 65), strings.Repeat("g", 64), 123} {
		input["sha256"] = bad
		suite.call(suite.public, "POST", configPath, token, input, 400)
	}
	input["sha256"] = strings.Repeat("A", 64)
	created := suite.call(suite.public, "POST", configPath, token, input, 201)
	input["sha256"] = strings.Repeat("a", 64)
	replay := suite.call(suite.public, "POST", configPath, token, input, 200)
	if !reflect.DeepEqual(created, replay) || created["sha256"] != input["sha256"] {
		test.Fatal(created, replay)
	}
	input["size"] = 0
	suite.call(suite.public, "POST", configPath, token, input, 409)
	delete(input, "size")
	delete(input, "sha256")
	suite.call(suite.public, "POST", configPath, token, input, 409)
	input["size"] = maxSafeInteger
	input["version"] = "r2"
	input["sequence"] = 2
	suite.call(suite.public, "POST", configPath, token, input, 201)
	suite.call(suite.public, "POST", configPath, token, input, 200)
	input["size"] = 123
	suite.call(suite.public, "POST", configPath, token, input, 409)
	latest, _ := suite.readManifest("/r/config/latest", "", 200)
	if !reflect.DeepEqual(latest["download"], map[string]any{"url": "/r/config/download/r2", "size": float64(maxSafeInteger)}) {
		test.Fatal(latest)
	}
}
