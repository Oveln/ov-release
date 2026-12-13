package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

type manifest struct {
	Version     string `json:"version"`
	Variant     string `json:"variant"`
	PublishedAt string `json:"published_at"`
	Download    struct {
		URL    string `json:"url"`
		Size   *int64 `json:"size,omitempty"`
		SHA256 string `json:"sha256,omitempty"`
	} `json:"download"`
	Blockmap *blockmap `json:"blockmap,omitempty"`
}

type blockmap struct {
	URL string `json:"url"`
}

func (app *server) activeManifest(req *http.Request) (manifest, error) {
	slug := req.PathValue("resource")
	variant, err := requestedVariant(req)
	if err != nil {
		return manifest{}, err
	}
	query := `SELECT version,published_at,size,sha256,blockmap_url<>''` + activeVariant
	args := []any{slug, variant}
	if version := req.PathValue("version"); version != "" {
		query += " AND version=?"
		args = append(args, version)
	} else {
		query += " ORDER BY sequence DESC LIMIT 1"
	}
	result := manifest{Variant: variant}
	var hasBlockmap bool
	err = app.db.QueryRowContext(req.Context(), query, args...).Scan(&result.Version, &result.PublishedAt, &result.Download.Size, &result.Download.SHA256, &hasBlockmap)
	if err != nil {
		return manifest{}, err
	}
	root := "/r/" + url.PathEscape(slug)
	segment := strings.ReplaceAll(url.PathEscape(result.Version), "+", "%2B")
	if variant != "default" {
		segment += "?variant=" + url.QueryEscape(variant)
	}
	result.Download.URL = root + "/download/" + segment
	if hasBlockmap {
		result.Blockmap = &blockmap{URL: root + "/blockmap/" + segment}
	}
	return result, nil
}

func (app *server) latest(out http.ResponseWriter, req *http.Request) {
	result, err := app.activeManifest(req)
	if !dbError(out, err) {
		respond(out, 200, map[string]string{"version": result.Version})
	}
}

func (app *server) manifest(out http.ResponseWriter, req *http.Request) {
	result, err := app.activeManifest(req)
	if dbError(out, err) {
		return
	}
	body, err := json.Marshal(result)
	if err != nil {
		fail(out, 500, "无法生成版本清单")
		return
	}
	etag := fmt.Sprintf(`"%x"`, sha256.Sum256(body))
	out.Header().Set("ETag", etag)
	out.Header().Set("Cache-Control", "no-cache")
	for _, line := range req.Header.Values("If-None-Match") {
		if strings.TrimSpace(line) == "*" {
			out.WriteHeader(http.StatusNotModified)
			return
		}
		for candidate := range strings.SplitSeq(line, ",") {
			if strings.TrimPrefix(strings.TrimSpace(candidate), "W/") == etag {
				out.WriteHeader(http.StatusNotModified)
				return
			}
		}
	}
	out.Header().Set("Content-Type", "application/json; charset=utf-8")
	out.Write(body)
}
