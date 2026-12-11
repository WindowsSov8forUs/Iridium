package update

// Updates by patches (kumo, 2026-12-11; docs/api.md "更新"): a release (scripts/release.sh patch)
// has, for each platform, its binary as a zstd patch from the release before it (its notes'
// <!-- iridium:from -->), and says each binary's sha256 (<!-- iridium:bin <os>-<arch> -->). An
// update that is a few releases on from this binary's goes by their patches, each made from the
// binary before it, here, and checked: a few MB, not the archive's 22. Anything amiss on the way
// (no way back to this binary's release, too many steps, patches as big as the archive nearly,
// this binary not its release's own: a build from source, a signed app, a changed file; a download
// or a binary made that does not check) is the archive, as before.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/klauspost/compress/zstd"

	"github.com/kumoSleeping/iridium/internal/api"
)

const (
	// maxHops: at most this many patches one after another; more, the archive.
	maxHops = 5
	// patchShare: the patches together at most this share (%) of the archive; more, the archive.
	patchShare = 60
)

// Patch is one step of an update by patches: the patch, and the sha256 of the binary it makes.
type Patch struct {
	Asset
	Bin string
}

// patchName is a release's patch of this platform's binary: a dot in it, an older Iridium takes
// it for no platform's download (assetPlatform).
func patchName() string { return "iridium-" + runtime.GOOS + "-" + runtime.GOARCH + ".patch" }

// sameTag: tags a and b name one release, with a v before it or not.
func sameTag(a, b string) bool { return strings.TrimPrefix(a, "v") == strings.TrimPrefix(b, "v") }

// patches is the way from this binary to release to by patches (Manifest.Patches), in order, and
// the sha256 this binary is to have for the first (its release's notes'): each release's patch
// back to this binary's release, found among rs or asked for by its tag. None where there is no
// such way (to is this binary's own release: installed again, by its archive), a step is missing,
// there are more than maxHops, or they come to more than patchShare of archive (to's archive's
// size); never an error: the archive is the way then.
func (u *Updater) patches(ctx context.Context, repo string, rs []release, to release, archive int64) ([]Patch, string) {
	if sameTag(to.Tag, u.o.Current) {
		return nil, ""
	}
	plat := runtime.GOOS + "-" + runtime.GOARCH
	find := func(tag string) (release, bool) {
		for _, r := range rs {
			if sameTag(r.Tag, tag) {
				return r, true
			}
		}
		var r release
		err := u.getJSON(ctx, strings.TrimSuffix(u.o.GitHubAPI, "/")+"/repos/"+repo+"/releases/tags/"+url.PathEscape(tag), "application/vnd.github+json", &r)
		return r, err == nil
	}
	var way []Patch
	var size int64
	for r := to; len(way) < maxHops; {
		from, bin := marker(r.Body, "from"), marker(r.Body, "bin "+plat)
		var p Patch
		for _, a := range r.Assets {
			if a.Name == patchName() {
				// GitHub's digest (every asset has one): a patch's sum is not looked for further.
				sum, _ := strings.CutPrefix(a.Digest, "sha256:")
				p = Patch{Asset: Asset{URL: a.URL, API: a.API, Size: a.Size, SHA256: sum}, Bin: bin}
			}
		}
		if from == "" || bin == "" || p.URL == "" || p.SHA256 == "" {
			return nil, ""
		}
		way = append([]Patch{p}, way...)
		if size += p.Size; size*100 > archive*patchShare {
			return nil, ""
		}
		before, ok := find(from)
		if !ok {
			return nil, ""
		}
		if sameTag(from, u.o.Current) {
			base := marker(before.Body, "bin "+plat)
			if base == "" {
				return nil, ""
			}
			return way, base
		}
		r = before
	}
	return nil, ""
}

// patched makes m's binary from exe by its patches (Manifest.Patches), as a file next to exe:
// exe checked to be the binary they start from (Manifest.Base), each patch's download against its
// sha256, each binary made against its own; the progress, their sizes together. The binaries are
// held in memory, one before and one after a step (some 50 MB each).
func (u *Updater) patched(ctx context.Context, m Manifest, exe string) (string, error) {
	cur, err := os.ReadFile(exe)
	if err != nil {
		return "", err
	}
	if sum := sha256.Sum256(cur); hex.EncodeToString(sum[:]) != m.Base {
		return "", errors.New("this binary is not its release's own")
	}
	var size int64
	for _, p := range m.Patches {
		size += p.Size
	}
	u.set(func(s *api.UpdateState) { s.Phase, s.Error, s.Got, s.Size = "downloading", "", 0, size })
	pr := &progress{u: u, size: size}
	for _, p := range m.Patches {
		if cur, err = u.step(ctx, p, cur, pr); err != nil {
			return "", err
		}
	}
	f, err := os.CreateTemp(filepath.Dir(exe), staging+"*"+exeExt)
	if err != nil {
		return "", err
	}
	_, err = f.Write(cur)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Chmod(f.Name(), 0o755)
	}
	if err != nil {
		os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}

// step is the binary patch p makes of old: p downloaded and checked, old its dictionary
// (zstd --patch-from, a window of up to 128 MB: --long=27), what it makes checked.
func (u *Updater) step(ctx context.Context, p Patch, old []byte, pr *progress) ([]byte, error) {
	resp, err := u.get(ctx, p.Asset)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var patch bytes.Buffer
	h := sha256.New()
	if _, err := io.Copy(io.MultiWriter(&patch, h, pr), io.LimitReader(resp.Body, MaxBinary+1)); err != nil {
		return nil, err
	}
	if !strings.EqualFold(hex.EncodeToString(h.Sum(nil)), p.SHA256) {
		return nil, fmt.Errorf("the patch's sha256 is %x, not %s", h.Sum(nil), p.SHA256)
	}
	d, err := zstd.NewReader(&patch, zstd.WithDecoderDictRaw(0, old), zstd.WithDecoderMaxWindow(1<<27),
		zstd.WithDecoderConcurrency(1), zstd.WithDecoderLowmem(true))
	if err != nil {
		return nil, err
	}
	defer d.Close()
	var out bytes.Buffer
	n, err := out.ReadFrom(io.LimitReader(d, MaxBinary+1))
	if err == nil && n > MaxBinary {
		err = errors.New("the patch makes too large a binary")
	}
	if err != nil {
		return nil, err
	}
	if sum := sha256.Sum256(out.Bytes()); hex.EncodeToString(sum[:]) != p.Bin {
		return nil, fmt.Errorf("the patch made a binary of sha256 %x, not %s", sum, p.Bin)
	}
	return out.Bytes(), nil
}
