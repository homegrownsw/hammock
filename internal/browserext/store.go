package browserext

import (
	"archive/zip"
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

// Where an extension came from.
const (
	SourceWebStore = "webstore"
	SourceFolder   = "folder"
)

// Limits on what one extension may unpack or copy to.
const (
	maxExtensionBytes = 200 << 20
	maxExtensionFiles = 20000
)

const metaFile = ".hammock.json"

// offFile lists the ids of the extensions turned off, apart from their folders so an update or a re-add
// keeps the choice.
const offFile = ".off.json"

// Extension is one installed extension.
type Extension struct {
	ID      string // Chrome extension id (32 letters a–p)
	Name    string // display name, its __MSG_x__ placeholder resolved
	Version string
	Source  string // "webstore" or "folder"
	Origin  string // for "folder": the folder it was copied from
	Dir     string // its unpacked folder in the store
	Icon    string // its largest PNG icon, "" if none
	Off     bool   // turned off: kept, but not loaded
}

type extMeta struct {
	Source string `json:"source"`
	Origin string `json:"origin,omitempty"`
}

// Store is the folder of unpacked extensions: <Dir>/<id> each, with updates waiting in <Dir>/.staged/<id>.
// Everything else in Dir starting with a dot is the store's own scratch space.
type Store struct {
	Dir string
	mu  sync.Mutex
}

func NewStore(dir string) *Store { return &Store{Dir: dir} }

// List returns the installed extensions by name.
func (s *Store) List() ([]Extension, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.list()
}

func (s *Store) list() ([]Extension, error) {
	entries, err := os.ReadDir(s.Dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []Extension
	for _, e := range entries {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		ext, err := loadExtension(filepath.Join(s.Dir, e.Name()))
		if err != nil {
			continue
		}
		out = append(out, ext)
	}
	off := s.offIDs()
	for i := range out {
		out[i].Off = off[out[i].ID]
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := strings.ToLower(out[i].Name), strings.ToLower(out[j].Name)
		if a != b {
			return a < b
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

// Get returns one installed extension, or an error wrapping os.ErrNotExist.
func (s *Store) Get(id string) (Extension, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.get(id)
}

func (s *Store) get(id string) (Extension, error) {
	if !isID(id) {
		return Extension{}, fmt.Errorf("extension %q: %w", id, os.ErrNotExist)
	}
	ext, err := loadExtension(filepath.Join(s.Dir, id))
	if errors.Is(err, fs.ErrNotExist) {
		return Extension{}, fmt.Errorf("extension %s: %w", id, os.ErrNotExist)
	}
	ext.Off = s.offIDs()[id]
	return ext, err
}

// LoadPaths are the folders to pass to Chromium's --load-extension: those turned on.
func (s *Store) LoadPaths() []string {
	exts, _ := s.List()
	paths := make([]string, 0, len(exts))
	for _, e := range exts {
		if !e.Off {
			paths = append(paths, e.Dir)
		}
	}
	return paths
}

// SetOff turns an installed extension off (kept, not loaded) or on again.
func (s *Store) SetOff(id string, off bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.get(id); err != nil {
		return err
	}
	return s.setOff(id, off)
}

func (s *Store) offIDs() map[string]bool {
	var ids []string
	if raw, err := os.ReadFile(filepath.Join(s.Dir, offFile)); err == nil {
		_ = json.Unmarshal(raw, &ids)
	}
	m := make(map[string]bool, len(ids))
	for _, id := range ids {
		m[id] = true
	}
	return m
}

func (s *Store) setOff(id string, off bool) error {
	m := s.offIDs()
	if m[id] == off {
		return nil
	}
	if off {
		m[id] = true
	} else {
		delete(m, id)
	}
	ids := make([]string, 0, len(m))
	for k := range m {
		ids = append(ids, k)
	}
	sort.Strings(ids)
	out, _ := json.Marshal(ids)
	if err := os.MkdirAll(s.Dir, 0o755); err != nil {
		return err
	}
	tmp := filepath.Join(s.Dir, offFile+".tmp-"+randSuffix())
	if err := os.WriteFile(tmp, out, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(s.Dir, offFile))
}

func loadExtension(dir string) (Extension, error) {
	raw, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	if err != nil {
		return Extension{}, err
	}
	m, err := parseManifest(raw)
	if err != nil {
		return Extension{}, err
	}
	ext := Extension{
		ID:      filepath.Base(dir),
		Version: m.str("version"),
		Dir:     dir,
		Icon:    findIcon(dir, m),
	}
	ext.Name = resolveName(dir, m.str("name"), m.str("default_locale"))
	if ext.Name == "" {
		ext.Name = ext.ID
	}
	var meta extMeta
	if raw, err := os.ReadFile(filepath.Join(dir, metaFile)); err == nil {
		_ = json.Unmarshal(raw, &meta)
	}
	ext.Source, ext.Origin = meta.Source, meta.Origin
	return ext, nil
}

// AddCRX installs a CRX3 file, replacing an earlier copy of the same extension from the same source.
func (s *Store) AddCRX(crx []byte, source, origin string) (Extension, error) {
	id, key, archive, err := ParseCRX(crx)
	if err != nil {
		return Extension{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if old, err := s.get(id); err == nil && old.Source != source {
		return Extension{}, fmt.Errorf("%s is already installed from %s", old.Name, describeSource(old))
	}
	tmp, err := s.unpackCRX(key, archive, extMeta{Source: source, Origin: origin})
	if err != nil {
		return Extension{}, err
	}
	defer os.RemoveAll(tmp)
	if err := s.install(tmp, id); err != nil {
		return Extension{}, err
	}
	return loadExtension(filepath.Join(s.Dir, id))
}

// Stage unpacks a verified update for an installed extension beside it; ApplyStaged puts it in place, once no
// browser has the old one loaded.
func (s *Store) Stage(crx []byte) (Extension, error) {
	id, key, archive, err := ParseCRX(crx)
	if err != nil {
		return Extension{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	old, err := s.get(id)
	if err != nil {
		return Extension{}, err
	}
	tmp, err := s.unpackCRX(key, archive, extMeta{Source: old.Source, Origin: old.Origin})
	if err != nil {
		return Extension{}, err
	}
	defer os.RemoveAll(tmp)
	staged := filepath.Join(s.Dir, ".staged")
	if err := os.MkdirAll(staged, 0o700); err != nil {
		return Extension{}, err
	}
	if err := replaceDir(tmp, filepath.Join(staged, id)); err != nil {
		return Extension{}, err
	}
	return loadExtension(filepath.Join(staged, id))
}

// ApplyStaged moves every staged update into place and returns the extensions it changed. An update for an
// extension removed since is dropped.
func (s *Store) ApplyStaged() ([]Extension, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	staged := filepath.Join(s.Dir, ".staged")
	entries, err := os.ReadDir(staged)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var changed []Extension
	var errs []error
	for _, e := range entries {
		src := filepath.Join(staged, e.Name())
		if !e.IsDir() || !isID(e.Name()) {
			os.RemoveAll(src)
			continue
		}
		if _, err := os.Stat(filepath.Join(s.Dir, e.Name(), "manifest.json")); err != nil {
			os.RemoveAll(src)
			continue
		}
		if err := s.install(src, e.Name()); err != nil {
			errs = append(errs, err)
			continue
		}
		if ext, err := loadExtension(filepath.Join(s.Dir, e.Name())); err == nil {
			changed = append(changed, ext)
		}
	}
	return changed, errors.Join(errs...)
}

// Remove uninstalls an extension and drops any update staged for it.
func (s *Store) Remove(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.get(id); err != nil {
		return err
	}
	os.RemoveAll(filepath.Join(s.Dir, ".staged", id))
	_ = s.setOff(id, false)
	// Out of the way first, so a removal that stops halfway doesn't leave a broken extension to load.
	aside := filepath.Join(s.Dir, ".rm-"+id+"-"+randSuffix())
	if err := os.Rename(filepath.Join(s.Dir, id), aside); err != nil {
		return err
	}
	return os.RemoveAll(aside)
}

// AddFolder copies an unpacked extension into the store. The copy gets a "key" when the folder's manifest
// has none, so its id stays the same each time the same folder is added again.
func (s *Store) AddFolder(dir string) (Extension, error) {
	origin, err := filepath.Abs(dir)
	if err != nil {
		return Extension{}, err
	}
	raw, err := os.ReadFile(filepath.Join(origin, "manifest.json"))
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return Extension{}, errors.New("that folder has no manifest.json")
		}
		return Extension{}, err
	}
	m, err := parseManifest(raw)
	if err != nil {
		return Extension{}, err
	}
	if err := m.checkVersion(); err != nil {
		return Extension{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	var key []byte
	if k := m.str("key"); k != "" {
		key, err = base64.StdEncoding.DecodeString(strings.Join(strings.Fields(k), ""))
		if err != nil {
			return Extension{}, fmt.Errorf("manifest.json key: %w", err)
		}
	} else {
		key, err = s.folderKey(origin)
		if err != nil {
			return Extension{}, err
		}
	}
	id := IDFromKey(key)
	if old, err := s.get(id); err == nil && old.Source != SourceFolder {
		return Extension{}, fmt.Errorf("%s is already installed from %s", old.Name, describeSource(old))
	}

	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return Extension{}, err
	}
	tmp, err := os.MkdirTemp(s.Dir, ".tmp-")
	if err != nil {
		return Extension{}, err
	}
	defer os.RemoveAll(tmp)
	if err := copyFolder(origin, tmp); err != nil {
		return Extension{}, err
	}
	if err := writeManifest(tmp, m, key); err != nil {
		return Extension{}, err
	}
	if err := writeMeta(tmp, extMeta{Source: SourceFolder, Origin: origin}); err != nil {
		return Extension{}, err
	}
	if err := s.install(tmp, id); err != nil {
		return Extension{}, err
	}
	return loadExtension(filepath.Join(s.Dir, id))
}

// folderKey is the key an earlier copy of this folder was given, or a new one.
func (s *Store) folderKey(origin string) ([]byte, error) {
	exts, err := s.list()
	if err != nil {
		return nil, err
	}
	for _, e := range exts {
		if e.Source != SourceFolder || e.Origin != origin {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(e.Dir, "manifest.json"))
		if err != nil {
			continue
		}
		m, err := parseManifest(raw)
		if err != nil {
			continue
		}
		if key, err := base64.StdEncoding.DecodeString(m.str("key")); err == nil && IDFromKey(key) == e.ID {
			return key, nil
		}
	}
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return nil, err
	}
	return x509.MarshalPKIXPublicKey(&priv.PublicKey)
}

func describeSource(e Extension) string {
	switch e.Source {
	case SourceWebStore:
		return "the Chrome Web Store"
	case SourceFolder:
		if e.Origin != "" {
			return e.Origin
		}
		return "a folder"
	}
	return "elsewhere"
}

// unpackCRX extracts an archive into a scratch folder in the store, ready to install: Chrome's _metadata
// (hashes only a packed install checks) gone, and the key in the manifest so the unpacked copy keeps its id.
func (s *Store) unpackCRX(key, archive []byte, meta extMeta) (string, error) {
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return "", err
	}
	tmp, err := os.MkdirTemp(s.Dir, ".tmp-")
	if err != nil {
		return "", err
	}
	ok := false
	defer func() {
		if !ok {
			os.RemoveAll(tmp)
		}
	}()
	if err := extractZip(archive, tmp); err != nil {
		return "", err
	}
	if err := os.RemoveAll(filepath.Join(tmp, "_metadata")); err != nil {
		return "", err
	}
	raw, err := os.ReadFile(filepath.Join(tmp, "manifest.json"))
	if err != nil {
		return "", errors.New("the extension has no manifest.json")
	}
	m, err := parseManifest(raw)
	if err != nil {
		return "", err
	}
	if err := m.checkVersion(); err != nil {
		return "", err
	}
	if err := writeManifest(tmp, m, key); err != nil {
		return "", err
	}
	if err := writeMeta(tmp, meta); err != nil {
		return "", err
	}
	ok = true
	return tmp, nil
}

func writeManifest(dir string, m manifest, key []byte) error {
	k, _ := json.Marshal(base64.StdEncoding.EncodeToString(key))
	m["key"] = k
	out, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "manifest.json"), append(out, '\n'), 0o644)
}

func writeMeta(dir string, meta extMeta) error {
	out, _ := json.Marshal(meta)
	return os.WriteFile(filepath.Join(dir, metaFile), out, 0o644)
}

// install puts a prepared folder in place as <Dir>/<id>.
func (s *Store) install(src, id string) error {
	if !isID(id) {
		return fmt.Errorf("bad extension id %q", id)
	}
	return replaceDir(src, filepath.Join(s.Dir, id))
}

// replaceDir renames src to dst, moving an existing dst aside first and back if that fails, so dst is
// always either the old folder or the new one.
func replaceDir(src, dst string) error {
	if err := os.Chmod(src, 0o755); err != nil {
		return err
	}
	if _, err := os.Lstat(dst); errors.Is(err, fs.ErrNotExist) {
		return os.Rename(src, dst)
	}
	old := filepath.Join(filepath.Dir(dst), ".old-"+filepath.Base(dst)+"-"+randSuffix())
	if err := os.Rename(dst, old); err != nil {
		return err
	}
	if err := os.Rename(src, dst); err != nil {
		_ = os.Rename(old, dst)
		return err
	}
	return os.RemoveAll(old)
}

func randSuffix() string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// extractZip unpacks an archive into dir, refusing paths that leave it, links, and archives too big to be an
// extension.
func extractZip(archive []byte, dir string) error {
	zr, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
	if err != nil {
		return fmt.Errorf("extension archive: %w", err)
	}
	if len(zr.File) > maxExtensionFiles {
		return errors.New("extension archive has too many files")
	}
	var total int64
	for _, f := range zr.File {
		name := strings.ReplaceAll(f.Name, `\`, "/")
		if name == "" || strings.HasPrefix(name, "/") || strings.Contains(name, ":") {
			return fmt.Errorf("extension archive has an unsafe path %q", f.Name)
		}
		for _, part := range strings.Split(name, "/") {
			if part == ".." {
				return fmt.Errorf("extension archive has an unsafe path %q", f.Name)
			}
		}
		clean := path.Clean(name)
		mode := f.Mode()
		if mode&fs.ModeSymlink != 0 || (!mode.IsRegular() && !mode.IsDir()) {
			return fmt.Errorf("extension archive has a link or special file %q", f.Name)
		}
		target := filepath.Join(dir, filepath.FromSlash(clean))
		if mode.IsDir() || strings.HasSuffix(name, "/") {
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		rc, err := f.Open()
		if err != nil {
			return fmt.Errorf("extension archive: %w", err)
		}
		n, err := writeCapped(target, rc, maxExtensionBytes-total)
		rc.Close()
		if err != nil {
			return err
		}
		total += n
	}
	return nil
}

// copyFolder copies an unpacked extension's files, leaving out links, special files and anything hidden
// (.git and the like) other than .well-known.
func copyFolder(src, dst string) error {
	var total int64
	files := 0
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil || rel == "." {
			return err
		}
		if n := d.Name(); strings.HasPrefix(n, ".") && n != ".well-known" {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		target := filepath.Join(dst, rel)
		switch {
		case d.IsDir():
			return os.MkdirAll(target, 0o755)
		case !d.Type().IsRegular():
			return nil
		}
		if files++; files > maxExtensionFiles {
			return errors.New("that folder has too many files to be an extension")
		}
		f, err := os.Open(p)
		if err != nil {
			return err
		}
		defer f.Close()
		n, err := writeCapped(target, f, maxExtensionBytes-total)
		total += n
		return err
	})
}

func writeCapped(target string, r io.Reader, limit int64) (int64, error) {
	out, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return 0, err
	}
	n, err := io.Copy(out, io.LimitReader(r, limit+1))
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return n, err
	}
	if n > limit {
		return n, errors.New("the extension is too big")
	}
	return n, nil
}

// OptionsURL is an installed extension's options page (options_ui.page, else
// MV2's options_page), as a chrome-extension: address; "" for none.
func (s *Store) OptionsURL(id string) string {
	e, err := s.Get(id)
	if err != nil {
		return ""
	}
	raw, err := os.ReadFile(filepath.Join(e.Dir, "manifest.json"))
	if err != nil {
		return ""
	}
	m, err := parseManifest(raw)
	if err != nil {
		return ""
	}
	page := m.str("options_page")
	var ui struct {
		Page string `json:"page"`
	}
	if b, ok := m["options_ui"]; ok && json.Unmarshal(b, &ui) == nil && ui.Page != "" {
		page = ui.Page
	}
	if _, ok := within(e.Dir, page); page == "" || !ok {
		return ""
	}
	return "chrome-extension://" + id + "/" + strings.TrimPrefix(page, "/")
}
