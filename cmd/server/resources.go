package main

import (
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

var slugPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,63}$`)
var versionPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]{0,127}$`)
var variantPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]{0,63}$`)
var sha256Pattern = regexp.MustCompile(`^[0-9a-fA-F]{64}$`)

const maxSafeInteger = 9007199254740991

type resource struct {
	Slug     string `json:"slug"`
	Name     string `json:"name"`
	HasToken bool   `json:"has_token"`
}

type variantName string

func (name *variantName) UnmarshalJSON(data []byte) error {
	var value string
	if err := json.Unmarshal(data, &value); err != nil || !variantPattern.MatchString(value) {
		return errors.New("invalid variant")
	}
	*name = variantName(value)
	return nil
}

func requestedVariant(req *http.Request) (string, error) {
	query, err := url.ParseQuery(req.URL.RawQuery)
	if err != nil {
		return "", sql.ErrNoRows
	}
	values, found := query["variant"]
	if !found {
		return "default", nil
	}
	if len(values) != 1 || !variantPattern.MatchString(values[0]) {
		return "", sql.ErrNoRows
	}
	return values[0], nil
}

type publication struct {
	Version     string      `json:"version"`
	Variant     variantName `json:"variant,omitempty"`
	DownloadURL string      `json:"download_url"`
	Sequence    int64       `json:"sequence"`
	BlockmapURL string      `json:"blockmap_url,omitempty"`
	Size        *int64      `json:"size,omitempty"`
	SHA256      string      `json:"sha256,omitempty"`
}

type release struct {
	publication
	PublishedAt      string  `json:"published_at"`
	RevokedAt        *string `json:"revoked_at,omitempty"`
	VersionRevokedAt *string `json:"version_revoked_at,omitempty"`
}

func (app *server) listResources(out http.ResponseWriter, req *http.Request) {
	rows, err := app.db.Query("SELECT slug,name,token_hash IS NOT NULL FROM resources ORDER BY slug")
	if dbError(out, err) {
		return
	}
	defer rows.Close()
	result := []resource{}
	for rows.Next() {
		var item resource
		if dbError(out, rows.Scan(&item.Slug, &item.Name, &item.HasToken)) {
			return
		}
		result = append(result, item)
	}
	if !dbError(out, rows.Err()) {
		respond(out, 200, result)
	}
}

func (app *server) createResource(out http.ResponseWriter, req *http.Request) {
	var input struct{ Slug, Name string }
	if !readJSON(out, req, &input) {
		return
	}
	input.Name = strings.TrimSpace(input.Name)
	if !slugPattern.MatchString(input.Slug) || input.Name == "" || len([]rune(input.Name)) > 100 {
		fail(out, 400, "请填写资源名称和有效的资源标识")
		return
	}
	result, err := app.db.Exec("INSERT INTO resources(slug,name) VALUES(?,?) ON CONFLICT(slug) DO NOTHING", input.Slug, input.Name)
	if dbError(out, err) {
		return
	}
	count, err := result.RowsAffected()
	if dbError(out, err) {
		return
	}
	if count == 0 {
		fail(out, 409, "资源标识已存在")
		return
	}
	respond(out, 201, resource{Slug: input.Slug, Name: input.Name})
}

func (app *server) history(out http.ResponseWriter, req *http.Request) {
	slug := req.PathValue("resource")
	var exists int
	if dbError(out, app.db.QueryRow("SELECT 1 FROM resources WHERE slug=?", slug).Scan(&exists)) {
		return
	}
	rows, err := app.db.Query(`SELECT version,variant,download_url,sequence,blockmap_url,size,sha256,published_at,
		COALESCE(variants.revoked_at,releases.revoked_at),releases.revoked_at
		FROM releases JOIN variants USING(resource,version) WHERE resource=? ORDER BY sequence DESC,variant`, slug)
	if dbError(out, err) {
		return
	}
	defer rows.Close()
	result := []release{}
	for rows.Next() {
		var item release
		if dbError(out, rows.Scan(&item.Version, &item.Variant, &item.DownloadURL, &item.Sequence, &item.BlockmapURL, &item.Size, &item.SHA256, &item.PublishedAt, &item.RevokedAt, &item.VersionRevokedAt)) {
			return
		}
		result = append(result, item)
	}
	if !dbError(out, rows.Err()) {
		respond(out, 200, result)
	}
}

func (input publication) valid() bool {
	return versionPattern.MatchString(input.Version) && input.Sequence > 0 && input.Sequence <= maxSafeInteger &&
		(input.Size == nil || *input.Size >= 0 && *input.Size <= maxSafeInteger) &&
		(input.SHA256 == "" || sha256Pattern.MatchString(input.SHA256)) &&
		validAddress(input.DownloadURL) && (input.BlockmapURL == "" || validAddress(input.BlockmapURL))
}

func validAddress(value string) bool {
	address, err := url.ParseRequestURI(value)
	return len(value) <= 4096 && err == nil && address.Scheme == "https" && address.Hostname() != "" && address.User == nil &&
		!strings.ContainsAny(value, " \\#")
}

func (app *server) publish(requireToken bool) http.HandlerFunc {
	return func(out http.ResponseWriter, req *http.Request) {
		slug := req.PathValue("resource")
		var digest [32]byte
		if requireToken {
			token, ok := strings.CutPrefix(req.Header.Get("Authorization"), "Bearer ")
			if !ok || len(token) != 64 {
				fail(out, 401, "需要资源发布令牌")
				return
			}
			digest = sha256.Sum256([]byte(token))
		}
		input := publication{Variant: "default"}
		if !readJSON(out, req, &input) {
			return
		}
		if !input.valid() {
			fail(out, 400, "请检查版本标识、正整数序号、HTTPS 地址、非负整数字节数和 64 位十六进制 SHA-256")
			return
		}
		input.SHA256 = strings.ToLower(input.SHA256)

		tx, err := app.db.BeginTx(req.Context(), nil)
		if dbError(out, err) {
			return
		}
		defer tx.Rollback()
		var stored []byte
		err = tx.QueryRow("SELECT token_hash FROM resources WHERE slug=?", slug).Scan(&stored)
		if requireToken && (errors.Is(err, sql.ErrNoRows) || err == nil && subtle.ConstantTimeCompare(stored, digest[:]) != 1) {
			fail(out, 401, "资源发布令牌无效")
			return
		}
		if dbError(out, err) {
			return
		}
		_, err = tx.Exec(`INSERT INTO releases(resource,version,sequence) VALUES(?,?,?) ON CONFLICT DO NOTHING`, slug, input.Version, input.Sequence)
		if dbError(out, err) {
			return
		}
		var active bool
		err = tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM releases WHERE resource=? AND version=? AND sequence=? AND revoked_at IS NULL)`,
			slug, input.Version, input.Sequence).Scan(&active)
		if dbError(out, err) {
			return
		}
		if !active {
			fail(out, 409, "版本与序号不匹配，或整版已撤回")
			return
		}
		item := release{publication: input, PublishedAt: time.Now().UTC().Format(time.RFC3339Nano)}
		result, err := tx.Exec(`INSERT INTO variants(resource,version,variant,download_url,blockmap_url,size,sha256,published_at)
			VALUES(?,?,?,?,?,?,?,?) ON CONFLICT DO NOTHING`, slug, input.Version, input.Variant, input.DownloadURL, input.BlockmapURL, input.Size, input.SHA256, item.PublishedAt)
		if dbError(out, err) {
			return
		}
		count, err := result.RowsAffected()
		if dbError(out, err) {
			return
		}
		if count == 0 {
			err = tx.QueryRow(`SELECT published_at FROM variants WHERE resource=? AND version=?
				AND variant=? AND download_url=? AND blockmap_url=? AND size IS ? AND sha256=? AND revoked_at IS NULL`,
				slug, input.Version, input.Variant, input.DownloadURL, input.BlockmapURL, input.Size, input.SHA256).Scan(&item.PublishedAt)
			if errors.Is(err, sql.ErrNoRows) {
				fail(out, 409, "该变体已发布且内容不同，或已撤回")
				return
			}
			if !dbError(out, err) {
				respond(out, 200, item)
			}
			return
		}
		if !dbError(out, tx.Commit()) {
			respond(out, 201, item)
		}
	}
}

func (app *server) revoke(out http.ResponseWriter, req *http.Request) {
	var revoked string
	query := `UPDATE releases SET revoked_at=COALESCE(revoked_at,?) WHERE resource=? AND version=?`
	args := []any{time.Now().UTC().Format(time.RFC3339Nano), req.PathValue("resource"), req.PathValue("version")}
	if variant := req.PathValue("variant"); variant != "" {
		query = `UPDATE variants SET revoked_at=COALESCE(revoked_at,
			(SELECT revoked_at FROM releases WHERE resource=variants.resource AND version=variants.version),?)
			WHERE resource=? AND version=? AND variant=?`
		args = append(args, variant)
	}
	err := app.db.QueryRow(query+" RETURNING revoked_at", args...).Scan(&revoked)
	if !dbError(out, err) {
		respond(out, 200, map[string]string{"revoked_at": revoked})
	}
}

const activeVariant = ` FROM releases JOIN variants USING(resource,version)
	WHERE resource=? AND variant=? AND releases.revoked_at IS NULL AND variants.revoked_at IS NULL`

func (app *server) redirect(blockmap bool) http.HandlerFunc {
	return func(out http.ResponseWriter, req *http.Request) {
		variant, err := requestedVariant(req)
		if dbError(out, err) {
			return
		}
		var address, manifest string
		err = app.db.QueryRow(`SELECT download_url,blockmap_url`+activeVariant+` AND version=?`, req.PathValue("resource"), variant, req.PathValue("version")).Scan(&address, &manifest)
		if dbError(out, err) {
			return
		}
		if blockmap {
			address = manifest
		}
		if address == "" {
			fail(out, 404, "此版本未配置分块清单")
			return
		}
		out.Header().Set("Location", address)
		out.WriteHeader(http.StatusMovedPermanently)
	}
}
