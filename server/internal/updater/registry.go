// Package updater checks OCI container registries for newer server images
// and coordinates container soft upgrades with an isolated local updater daemon.
package updater

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"quietdesk/server/internal/outbound"
)

const (
	DefaultImageRepo = "ghcr.io/nxiaok/quietdesk-server"
	DefaultImageTag  = "latest"
	DefaultIPCDir    = "/var/lib/quietdesk-updater"
)

var (
	ErrInvalidRepo   = errors.New("镜像仓库地址无效")
	ErrInvalidTag    = errors.New("镜像标签格式无效")
	ErrInvalidDigest = errors.New("镜像摘要格式无效")
	ErrNotPublished  = errors.New("远端镜像仓库尚未发布此标签")

	repoPathPattern = regexp.MustCompile(`^[a-z0-9]+(?:[._-][a-z0-9]+)*(?:/[a-z0-9]+(?:[._-][a-z0-9]+)*)+$`)
	tagPattern      = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]{0,127}$`)
	digestPattern   = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
)

const acceptManifestHeaders = "application/vnd.oci.image.index.v1+json, " +
	"application/vnd.docker.distribution.manifest.list.v2+json, " +
	"application/vnd.oci.image.manifest.v1+json, " +
	"application/vnd.docker.distribution.manifest.v2+json"

// RemoteImage describes the metadata resolved from the remote OCI registry.
type RemoteImage struct {
	Repository string   `json:"repository"`
	Tag        string   `json:"tag"`
	Digest     string   `json:"digest"`
	Version    string   `json:"version,omitempty"`
	Revision   string   `json:"revision,omitempty"`
	CreatedAt  int64    `json:"createdAt,omitempty"`
	Platforms  []string `json:"platforms,omitempty"`
	CheckedAt  int64    `json:"checkedAt"`
}

// ParseImageRepo splits "ghcr.io/nxiaok/quietdesk-server" into registry host and repository path.
func ParseImageRepo(raw string) (registry string, repoPath string, normalized string, err error) {
	trimmed := strings.TrimSpace(raw)
	slash := strings.IndexByte(trimmed, '/')
	if slash <= 0 || slash == len(trimmed)-1 {
		return "", "", "", ErrInvalidRepo
	}
	host := strings.ToLower(trimmed[:slash])
	path := strings.ToLower(trimmed[slash+1:])
	base, normErr := outbound.NormalizeHTTPS("https://" + host)
	if normErr != nil || !strings.HasPrefix(base, "https://") {
		return "", "", "", ErrInvalidRepo
	}
	host = strings.TrimPrefix(base, "https://")
	if strings.Contains(host, "/") || !repoPathPattern.MatchString(path) {
		return "", "", "", ErrInvalidRepo
	}
	return host, path, host + "/" + path, nil
}

// ValidTag reports whether tag is a valid OCI tag token.
func ValidTag(tag string) bool {
	return tagPattern.MatchString(strings.TrimSpace(tag))
}

// ValidDigest reports whether digest is a canonical sha256 digest.
func ValidDigest(digest string) bool {
	return digestPattern.MatchString(strings.TrimSpace(digest))
}

// CompareSemver compares two X.Y.Z semantic version strings.
// The boolean result is false when either string is not a strict 3-part non-negative semver.
func CompareSemver(a, b string) (int, bool) {
	pa, oka := parseSemver(a)
	pb, okb := parseSemver(b)
	if !oka || !okb {
		return 0, false
	}
	for i := range 3 {
		if pa[i] != pb[i] {
			if pa[i] > pb[i] {
				return 1, true
			}
			return -1, true
		}
	}
	return 0, true
}

func parseSemver(raw string) ([3]int, bool) {
	v := strings.TrimPrefix(strings.TrimSpace(raw), "v")
	parts := strings.Split(v, ".")
	if len(parts) != 3 {
		return [3]int{}, false
	}
	var out [3]int
	for i, part := range parts {
		if part == "" || (len(part) > 1 && part[0] == '0') {
			return [3]int{}, false
		}
		n, err := strconv.Atoi(part)
		if err != nil || n < 0 {
			return [3]int{}, false
		}
		out[i] = n
	}
	return out, true
}

// HasUpdate determines whether remote represents an upgrade over the running instance.
func HasUpdate(localVersion, localRevision, runningDigest string, remote RemoteImage) bool {
	if !ValidDigest(remote.Digest) {
		return false
	}
	runningDigest = strings.TrimSpace(runningDigest)
	if runningDigest != "" && runningDigest == remote.Digest {
		return false
	}
	cmp, bothSemver := CompareSemver(remote.Version, localVersion)
	if bothSemver {
		if cmp > 0 {
			return true
		}
		if cmp < 0 {
			return false
		}
		// Same semantic version: offer upgrade when digest or git revision changed.
		if runningDigest != "" && runningDigest != remote.Digest {
			return true
		}
		if localRevision != "" && remote.Revision != "" && !strings.EqualFold(localRevision, remote.Revision) {
			return true
		}
		return false
	}
	if runningDigest != "" && runningDigest != remote.Digest {
		return true
	}
	if localRevision != "" && remote.Revision != "" && !strings.EqualFold(localRevision, remote.Revision) {
		return true
	}
	return false
}

// RegistryClient queries an OCI Distribution v2 registry over HTTPS.
type RegistryClient struct {
	HTTPClient  *http.Client
	RegistryURL string // optional HTTPS base URL override for testing
	BearerToken string // optional registry PAT / token for private GHCR packages
	Now         func() time.Time
}

func (c *RegistryClient) client() *http.Client {
	if c.HTTPClient != nil {
		return c.HTTPClient
	}
	return outbound.NewClient(nil)
}

func (c *RegistryClient) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

type ociDescriptor struct {
	MediaType   string            `json:"mediaType"`
	Digest      string            `json:"digest"`
	Annotations map[string]string `json:"annotations"`
	Platform    *struct {
		Architecture string `json:"architecture"`
		OS           string `json:"os"`
	} `json:"platform"`
}

type ociManifestOrIndex struct {
	MediaType   string            `json:"mediaType"`
	Annotations map[string]string `json:"annotations"`
	Manifests   []ociDescriptor   `json:"manifests"`
	Config      *ociDescriptor    `json:"config"`
}

type ociImageConfig struct {
	Created string `json:"created"`
	Config  struct {
		Labels map[string]string `json:"Labels"`
	} `json:"config"`
}

// CheckLatest resolves the manifest digest, version, revision, and creation time for imageRepo:tag.
func (c *RegistryClient) CheckLatest(ctx context.Context, imageRepo, tag string) (RemoteImage, error) {
	registryHost, repoPath, normalizedRepo, err := ParseImageRepo(imageRepo)
	if err != nil {
		return RemoteImage{}, err
	}
	tag = strings.TrimSpace(tag)
	if tag == "" {
		tag = DefaultImageTag
	}
	if !ValidTag(tag) {
		return RemoteImage{}, ErrInvalidTag
	}
	baseURL := "https://" + registryHost
	if c.RegistryURL != "" {
		normalizedBase, baseErr := outbound.NormalizeHTTPS(c.RegistryURL)
		if baseErr != nil {
			return RemoteImage{}, baseErr
		}
		baseURL = normalizedBase
	}

	manifestURL := fmt.Sprintf("%s/v2/%s/manifests/%s", baseURL, repoPath, url.PathEscape(tag))
	body, digest, token, err := c.fetchAuthenticated(ctx, manifestURL, acceptManifestHeaders, "")
	if err != nil {
		return RemoteImage{}, err
	}

	var parsed ociManifestOrIndex
	if err := json.Unmarshal(body, &parsed); err != nil {
		return RemoteImage{}, errors.New("无法解析远端镜像清单")
	}

	result := RemoteImage{
		Repository: normalizedRepo,
		Tag:        tag,
		Digest:     digest,
		CheckedAt:  c.now().Unix(),
	}
	applyAnnotations(&result, parsed.Annotations)

	if len(parsed.Manifests) > 0 {
		var chosen *ociDescriptor
		for i := range parsed.Manifests {
			m := &parsed.Manifests[i]
			if m.Platform == nil || m.Platform.OS == "" || m.Platform.OS == "unknown" || m.Platform.Architecture == "unknown" {
				continue
			}
			plat := m.Platform.OS + "/" + m.Platform.Architecture
			result.Platforms = append(result.Platforms, plat)
			if m.Platform.OS == "linux" && m.Platform.Architecture == runtime.GOARCH {
				chosen = m
			} else if chosen == nil && m.Platform.OS == "linux" && m.Platform.Architecture == "amd64" {
				chosen = m
			} else if chosen == nil {
				chosen = m
			}
		}
		if chosen != nil {
			applyAnnotations(&result, chosen.Annotations)
			if (result.Version == "" || result.CreatedAt == 0) && ValidDigest(chosen.Digest) {
				subURL := fmt.Sprintf("%s/v2/%s/manifests/%s", baseURL, repoPath, url.PathEscape(chosen.Digest))
				if subBody, _, nextToken, subErr := c.fetchAuthenticated(ctx, subURL, acceptManifestHeaders, token); subErr == nil {
					token = nextToken
					var sub ociManifestOrIndex
					if json.Unmarshal(subBody, &sub) == nil {
						applyAnnotations(&result, sub.Annotations)
						if (result.Version == "" || result.CreatedAt == 0) && sub.Config != nil && ValidDigest(sub.Config.Digest) {
							c.populateFromConfigBlob(ctx, baseURL, repoPath, sub.Config.Digest, token, &result)
						}
					}
				}
			}
		}
	} else if parsed.Config != nil && (result.Version == "" || result.CreatedAt == 0) && ValidDigest(parsed.Config.Digest) {
		c.populateFromConfigBlob(ctx, baseURL, repoPath, parsed.Config.Digest, token, &result)
	}

	return result, nil
}

func (c *RegistryClient) populateFromConfigBlob(ctx context.Context, baseURL, repoPath, configDigest, token string, out *RemoteImage) {
	blobURL := fmt.Sprintf("%s/v2/%s/blobs/%s", baseURL, repoPath, url.PathEscape(configDigest))
	body, _, _, err := c.fetchAuthenticated(ctx, blobURL, "application/vnd.oci.image.config.v1+json, application/vnd.docker.container.image.v1+json, application/json", token)
	if err != nil {
		return
	}
	var cfg ociImageConfig
	if json.Unmarshal(body, &cfg) != nil {
		return
	}
	applyAnnotations(out, cfg.Config.Labels)
	if out.CreatedAt == 0 && cfg.Created != "" {
		if t, err := time.Parse(time.RFC3339Nano, cfg.Created); err == nil {
			out.CreatedAt = t.Unix()
		}
	}
}

func applyAnnotations(out *RemoteImage, values map[string]string) {
	if len(values) == 0 {
		return
	}
	if out.Version == "" {
		out.Version = strings.TrimSpace(values["org.opencontainers.image.version"])
	}
	if out.Revision == "" {
		out.Revision = strings.TrimSpace(values["org.opencontainers.image.revision"])
	}
	if out.CreatedAt == 0 {
		if raw := strings.TrimSpace(values["org.opencontainers.image.created"]); raw != "" {
			if t, err := time.Parse(time.RFC3339Nano, raw); err == nil {
				out.CreatedAt = t.Unix()
			}
		}
	}
}

func (c *RegistryClient) fetchAuthenticated(ctx context.Context, targetURL, accept, token string) ([]byte, string, string, error) {
	res, err := c.doGET(ctx, targetURL, accept, token)
	if err != nil {
		return nil, "", token, err
	}
	if res.StatusCode == http.StatusUnauthorized {
		challenge := res.Header.Get("Www-Authenticate")
		_ = res.Body.Close()
		newToken, authErr := c.exchangeBearerToken(ctx, challenge)
		if authErr != nil {
			return nil, "", "", authErr
		}
		token = newToken
		res, err = c.doGET(ctx, targetURL, accept, token)
		if err != nil {
			return nil, "", token, err
		}
	}
	defer res.Body.Close()

	if res.StatusCode == http.StatusNotFound || res.StatusCode == http.StatusForbidden {
		if res.StatusCode == http.StatusNotFound {
			return nil, "", token, ErrNotPublished
		}
		return nil, "", token, errors.New("镜像仓库拒绝访问（若为私有镜像包，请检查访问凭据或将包设为公开）")
	}
	if res.StatusCode != http.StatusOK {
		return nil, "", token, fmt.Errorf("镜像仓库返回异常状态 HTTP %d", res.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, outbound.MaxResponseBytes+1))
	if err != nil {
		return nil, "", token, errors.New("读取镜像仓库响应失败")
	}
	if len(body) > outbound.MaxResponseBytes {
		return nil, "", token, outbound.ErrResponseLimit
	}
	sum := sha256.Sum256(body)
	computed := "sha256:" + hex.EncodeToString(sum[:])
	headerDigest := strings.TrimSpace(res.Header.Get("Docker-Content-Digest"))
	if ValidDigest(headerDigest) && headerDigest != computed {
		return nil, "", token, errors.New("镜像清单摘要校验不一致")
	}
	return body, computed, token, nil
}

func (c *RegistryClient) doGET(ctx context.Context, rawURL, accept, bearer string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	res, err := c.client().Do(req)
	if err != nil {
		return nil, err
	}
	switch res.StatusCode {
	case http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther, http.StatusTemporaryRedirect, http.StatusPermanentRedirect:
		loc := res.Header.Get("Location")
		_ = res.Body.Close()
		if loc == "" {
			return nil, errors.New("镜像仓库返回空重定向地址")
		}
		nextURL, parseErr := req.URL.Parse(loc)
		if parseErr != nil || nextURL.Scheme != "https" || nextURL.User != nil {
			return nil, outbound.ErrEndpoint
		}
		redirectReq, reqErr := http.NewRequestWithContext(ctx, http.MethodGet, nextURL.String(), nil)
		if reqErr != nil {
			return nil, reqErr
		}
		if accept != "" {
			redirectReq.Header.Set("Accept", accept)
		}
		// Never forward registry bearer tokens across hosts (e.g. Azure Blob CDN).
		if strings.EqualFold(nextURL.Host, req.URL.Host) && bearer != "" {
			redirectReq.Header.Set("Authorization", "Bearer "+bearer)
		}
		return c.client().Do(redirectReq)
	default:
		return res, nil
	}
}

func (c *RegistryClient) exchangeBearerToken(ctx context.Context, challenge string) (string, error) {
	params := parseBearerChallenge(challenge)
	realm := params["realm"]
	if realm == "" {
		return "", errors.New("镜像仓库未提供有效认证入口")
	}
	realmURL, err := url.Parse(realm)
	if err != nil || realmURL.Scheme != "https" || realmURL.User != nil || realmURL.Hostname() == "" {
		return "", outbound.ErrEndpoint
	}
	q := realmURL.Query()
	if service := params["service"]; service != "" {
		q.Set("service", service)
	}
	if scope := params["scope"]; scope != "" {
		q.Set("scope", scope)
	}
	realmURL.RawQuery = q.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, realmURL.String(), nil)
	if err != nil {
		return "", err
	}
	if tok := strings.TrimSpace(c.BearerToken); tok != "" {
		req.SetBasicAuth("token", tok)
	}
	res, err := c.client().Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusNotFound {
		return "", ErrNotPublished
	}
	if res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden {
		return "", errors.New("镜像仓库令牌申请被拒绝（若为私有包请配置访问令牌或公开镜像包）")
	}
	if res.StatusCode != http.StatusOK {
		return "", fmt.Errorf("镜像仓库令牌服务返回 HTTP %d", res.StatusCode)
	}
	var payload struct {
		Token       string `json:"token"`
		AccessToken string `json:"access_token"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 64*1024)).Decode(&payload); err != nil {
		return "", errors.New("无法解析镜像仓库访问令牌")
	}
	if payload.Token != "" {
		return payload.Token, nil
	}
	if payload.AccessToken != "" {
		return payload.AccessToken, nil
	}
	return "", errors.New("镜像仓库返回了空访问令牌")
}

func parseBearerChallenge(header string) map[string]string {
	out := map[string]string{}
	trimmed := strings.TrimSpace(header)
	if len(trimmed) < 7 || !strings.EqualFold(trimmed[:7], "Bearer ") {
		return out
	}
	rest := strings.TrimSpace(trimmed[7:])
	for len(rest) > 0 {
		eq := strings.IndexByte(rest, '=')
		if eq <= 0 {
			break
		}
		key := strings.ToLower(strings.TrimSpace(rest[:eq]))
		rest = strings.TrimSpace(rest[eq+1:])
		if len(rest) == 0 {
			break
		}
		if rest[0] == '"' {
			rest = rest[1:]
			var val strings.Builder
			for i := 0; i < len(rest); i++ {
				if rest[i] == '\\' && i+1 < len(rest) {
					i++
					val.WriteByte(rest[i])
					continue
				}
				if rest[i] == '"' {
					out[key] = val.String()
					rest = strings.TrimSpace(rest[i+1:])
					rest = strings.TrimSpace(strings.TrimPrefix(rest, ","))
					goto nextParam
				}
				val.WriteByte(rest[i])
			}
			out[key] = val.String()
			break
		} else {
			comma := strings.IndexByte(rest, ',')
			if comma < 0 {
				out[key] = strings.TrimSpace(rest)
				break
			}
			out[key] = strings.TrimSpace(rest[:comma])
			rest = strings.TrimSpace(rest[comma+1:])
		}
	nextParam:
	}
	return out
}
