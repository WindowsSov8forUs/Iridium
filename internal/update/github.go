package update

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/kumoSleeping/iridium/internal/version"
)

const (
	// tokenCooldown is how long a GitHub token that returned 401/403 (without a rate-limit reset
	// header) is skipped before trying it again.
	tokenCooldown = 10 * time.Minute
	maxCooldown   = time.Hour
	maxETagCache  = 64
)

type cachedJSON struct {
	etag string
	body []byte
}

// httpStatusError preserves an HTTP status code so callers can detect 403/429 rate limits while
// keeping the exact error text ("403 Forbidden").
type httpStatusError struct {
	code   int
	status string
}

func (e httpStatusError) Error() string { return e.status }

func isRateLimited(err error) bool {
	var se httpStatusError
	return errors.As(err, &se) && (se.code == http.StatusForbidden || se.code == http.StatusTooManyRequests)
}

func sameOrigin(a, b *url.URL) bool {
	if a == nil || b == nil {
		return false
	}
	return strings.EqualFold(a.Scheme, b.Scheme) && strings.EqualFold(a.Host, b.Host)
}

// isGitHubAPI reports whether rawURL targets u.o.GitHubAPI (same scheme and host). Tokens are
// never attached to any other host.
func (u *Updater) isGitHubAPI(rawURL string) bool {
	base, err1 := url.Parse(u.o.GitHubAPI)
	target, err2 := url.Parse(rawURL)
	return err1 == nil && err2 == nil && base.Host != "" && sameOrigin(base, target)
}

// apiClient returns a shallow clone of u.o.Client that explicitly strips Authorization on
// cross-origin redirects (such as GitHub release asset API URLs redirecting to CDN hosts).
func (u *Updater) apiClient() *http.Client {
	c := *u.o.Client
	prev := c.CheckRedirect
	c.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) > 0 && !sameOrigin(req.URL, via[0].URL) {
			req.Header.Del("Authorization")
		}
		if prev != nil {
			return prev(req, via)
		}
		if len(via) >= 10 {
			return errors.New("stopped after 10 redirects")
		}
		return nil
	}
	return &c
}

func (u *Updater) nowTime() time.Time {
	if u.now != nil {
		return u.now()
	}
	return time.Now()
}

// candidateTokens returns active non-guest GitHub tokens (skipping duplicates and cooled-down ones).
func (u *Updater) candidateTokens() []string {
	if u.o.GitHubTokens == nil {
		return nil
	}
	raw := u.o.GitHubTokens()
	if len(raw) == 0 {
		return nil
	}
	now := u.nowTime()
	u.mu.Lock()
	defer u.mu.Unlock()
	seen := make(map[[32]byte]struct{}, len(raw))
	var out []string
	for _, tok := range raw {
		tok = strings.TrimSpace(tok)
		if tok == "" {
			continue
		}
		key := sha256.Sum256([]byte(tok))
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		if until, ok := u.tokenCool[key]; ok {
			if now.Before(until) {
				continue
			}
			delete(u.tokenCool, key)
		}
		out = append(out, tok)
	}
	return out
}

func (u *Updater) coolToken(tok string, resp *http.Response) {
	now := u.nowTime()
	until := now.Add(tokenCooldown)
	if resp.StatusCode == http.StatusForbidden && resp.Header.Get("X-RateLimit-Remaining") == "0" {
		if sec, err := strconv.ParseInt(resp.Header.Get("X-RateLimit-Reset"), 10, 64); err == nil {
			if reset := time.Unix(sec, 0); reset.After(now) {
				if reset.Sub(now) > maxCooldown {
					reset = now.Add(maxCooldown)
				}
				until = reset
			}
		}
	}
	key := sha256.Sum256([]byte(tok))
	u.mu.Lock()
	if u.tokenCool == nil {
		u.tokenCool = map[[32]byte]time.Time{}
	}
	u.tokenCool[key] = until
	u.mu.Unlock()
}

// doGitHubAPI sends a GET to a GitHubAPI URL, trying each active non-guest token in order before
// silently falling back to an anonymous request if tokens fail with 401/403.
func (u *Updater) doGitHubAPI(ctx context.Context, rawURL, accept, etag string) (*http.Response, error) {
	tokens := append(u.candidateTokens(), "")
	client := u.apiClient()
	for i, tok := range tokens {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
		if err != nil {
			return nil, err
		}
		if accept != "" {
			req.Header.Set("Accept", accept)
		}
		req.Header.Set("User-Agent", "iridium/"+u.o.Current)
		if etag != "" {
			req.Header.Set("If-None-Match", etag)
		}
		if tok != "" {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
		resp, err := client.Do(req)
		if err != nil {
			return nil, err
		}
		if tok != "" && (resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden) && i < len(tokens)-1 {
			u.coolToken(tok, resp)
			resp.Body.Close()
			continue
		}
		return resp, nil
	}
	return nil, errors.New("no request attempted")
}

func (u *Updater) cachedETag(rawURL string) (cachedJSON, bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	c, ok := u.etagCache[rawURL]
	return c, ok
}

func (u *Updater) storeETag(rawURL, etag string, body []byte) {
	if etag == "" {
		return
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.etagCache == nil {
		u.etagCache = map[string]cachedJSON{}
	}
	if _, exists := u.etagCache[rawURL]; !exists && len(u.etagCache) >= maxETagCache {
		clear(u.etagCache)
	}
	u.etagCache[rawURL] = cachedJSON{etag: etag, body: slices.Clone(body)}
}

func (u *Updater) dropETag(rawURL string) {
	u.mu.Lock()
	delete(u.etagCache, rawURL)
	u.mu.Unlock()
}

// getJSON fetches JSON from rawURL with ETag/If-None-Match caching and, when targeting GitHubAPI,
// scoped non-guest token authentication with failover to anonymous.
func (u *Updater) getJSON(ctx context.Context, rawURL, accept string, v any) error {
	cached, hasCache := u.cachedETag(rawURL)
	for attempt := 0; attempt < 2; attempt++ {
		etag := ""
		if hasCache {
			etag = cached.etag
		}
		var (
			resp *http.Response
			err  error
		)
		if u.isGitHubAPI(rawURL) {
			resp, err = u.doGitHubAPI(ctx, rawURL, accept, etag)
		} else {
			req, rerr := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
			if rerr != nil {
				return rerr
			}
			if accept != "" {
				req.Header.Set("Accept", accept)
			}
			req.Header.Set("User-Agent", "iridium/"+u.o.Current)
			if etag != "" {
				req.Header.Set("If-None-Match", etag)
			}
			resp, err = u.o.Client.Do(req)
		}
		if err != nil {
			return err
		}
		if resp.StatusCode == http.StatusNotModified && hasCache {
			resp.Body.Close()
			if err := json.Unmarshal(cached.body, v); err == nil {
				return nil
			}
			u.dropETag(rawURL)
			hasCache = false
			continue
		}
		if resp.StatusCode != http.StatusOK {
			se := httpStatusError{code: resp.StatusCode, status: resp.Status}
			resp.Body.Close()
			return se
		}
		body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		resp.Body.Close()
		if err != nil {
			return err
		}
		if err := json.Unmarshal(body, v); err != nil {
			return err
		}
		u.storeETag(rawURL, resp.Header.Get("ETag"), body)
		return nil
	}
	return errors.New("cached response decode failed")
}

// githubWebManifest falls back to GitHub web endpoints (no API rate limit) when GitHubAPI returns
// 403/429: stable uses /releases/latest 302 redirect; beta uses /releases.atom. Both resolve assets
// and SHA256 verification from the release's SHA256SUMS download URL (skipping delta patches).
func (u *Updater) githubWebManifest(ctx context.Context, repo string, beta bool) (Manifest, error) {
	if u.o.GitHubWeb == "" {
		return Manifest{}, errors.New("no github web base")
	}
	if !beta {
		tag, err := u.webLatestTag(ctx, repo)
		if err != nil {
			return Manifest{}, err
		}
		if !Stable(tag) {
			return Manifest{}, fmt.Errorf("github %s: latest tag %q is not a stable release", repo, tag)
		}
		if !u.offers(tag, false) {
			return Manifest{Version: tag}, nil
		}
		return u.webReleaseManifest(ctx, repo, tag)
	}
	tag, ok, err := u.webAtomTag(ctx, repo)
	if err != nil {
		return Manifest{}, err
	}
	if !ok {
		return Manifest{}, nil
	}
	if !u.offers(tag, true) {
		return Manifest{Version: tag}, nil
	}
	return u.webReleaseManifest(ctx, repo, tag)
}

func (u *Updater) webLatestTag(ctx context.Context, repo string) (string, error) {
	noRedirect := *u.o.Client
	noRedirect.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	latestURL := strings.TrimSuffix(u.o.GitHubWeb, "/") + "/" + repo + "/releases/latest"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, latestURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "iridium/"+u.o.Current)
	resp, err := noRedirect.Do(req)
	if err != nil {
		return "", err
	}
	resp.Body.Close()
	if resp.StatusCode < 300 || resp.StatusCode >= 400 {
		return "", httpStatusError{code: resp.StatusCode, status: resp.Status}
	}
	tag := tagFromReleaseURL(resp.Header.Get("Location"))
	if tag == "" {
		return "", errors.New("no release tag in redirect")
	}
	return tag, nil
}

type atomFeed struct {
	Entries []atomEntry `xml:"entry"`
}

type atomEntry struct {
	ID      string `xml:"id"`
	Updated string `xml:"updated"`
	Title   string `xml:"title"`
	Links   []struct {
		Href string `xml:"href,attr"`
	} `xml:"link"`
}

func (u *Updater) webAtomTag(ctx context.Context, repo string) (string, bool, error) {
	atomURL := strings.TrimSuffix(u.o.GitHubWeb, "/") + "/" + repo + "/releases.atom"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, atomURL, nil)
	if err != nil {
		return "", false, err
	}
	req.Header.Set("Accept", "application/atom+xml, application/xml")
	req.Header.Set("User-Agent", "iridium/"+u.o.Current)
	resp, err := u.o.Client.Do(req)
	if err != nil {
		return "", false, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", false, httpStatusError{code: resp.StatusCode, status: resp.Status}
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return "", false, err
	}
	var feed atomFeed
	if err := xml.Unmarshal(body, &feed); err != nil {
		return "", false, err
	}
	floor := StableFloor(u.o.Current, u.o.Base)
	type cand struct {
		tag     string
		updated string
	}
	var cands []cand
	floorAt := ""
	for _, e := range feed.Entries {
		tag := ""
		for _, l := range e.Links {
			if t := tagFromReleaseURL(l.Href); t != "" {
				tag = t
				break
			}
		}
		if tag == "" {
			if i := strings.LastIndex(e.ID, "/"); i >= 0 && i+1 < len(e.ID) {
				tag = e.ID[i+1:]
			}
		}
		tag = strings.TrimSpace(tag)
		if tag == "" {
			continue
		}
		if Stable(tag) && !Newer(tag, floor) {
			if e.Updated > floorAt {
				floorAt = e.Updated
			}
			continue
		}
		if Stable(tag) && Newer(tag, floor) || version.IsBeta(tag) {
			cands = append(cands, cand{tag: tag, updated: e.Updated})
		}
	}
	var since []cand
	for _, c := range cands {
		if version.IsBeta(c.tag) && floorAt != "" && c.updated <= floorAt {
			continue
		}
		since = append(since, c)
	}
	if len(since) == 0 {
		return "", false, nil
	}
	slices.SortStableFunc(since, func(a, b cand) int { return strings.Compare(b.updated, a.updated) })
	return since[0].tag, true, nil
}

func tagFromReleaseURL(raw string) string {
	const marker = "/releases/tag/"
	_, rest, ok := strings.Cut(raw, marker)
	if !ok {
		return ""
	}
	rest, _, _ = strings.Cut(rest, "?")
	rest, _, _ = strings.Cut(rest, "#")
	rest = strings.Trim(rest, "/")
	if rest == "" || strings.Contains(rest, "/") {
		return ""
	}
	if dec, err := url.PathUnescape(rest); err == nil {
		return dec
	}
	return rest
}

func (u *Updater) webReleaseManifest(ctx context.Context, repo, tag string) (Manifest, error) {
	base := strings.TrimSuffix(u.o.GitHubWeb, "/") + "/" + repo + "/releases/download/" + url.PathEscape(tag) + "/"
	var (
		listed map[string]string
		err    error
	)
	for _, name := range []string{"SHA256SUMS", "SHA256SUMS.txt"} {
		listed, err = u.sums(ctx, Asset{URL: base + name})
		if err == nil && len(listed) > 0 {
			break
		}
	}
	if err != nil {
		return Manifest{}, fmt.Errorf("github %s: %s SHA256SUMS: %w", repo, tag, err)
	}
	m := Manifest{Version: tag, Platforms: map[string]Asset{}}
	for name, sum := range listed {
		plat, ok := assetPlatform(name)
		if !ok {
			continue
		}
		if old, dup := m.Platforms[plat]; dup && strings.HasSuffix(old.URL, ".tar.gz") {
			continue
		}
		m.Platforms[plat] = Asset{URL: base + url.PathEscape(name), SHA256: sum}
	}
	if len(m.Platforms) == 0 {
		return Manifest{}, fmt.Errorf("github %s: %s SHA256SUMS has no platform binaries", repo, tag)
	}
	return m, nil
}
