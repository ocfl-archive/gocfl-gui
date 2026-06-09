package fsuri

import (
	"fmt"
	"io"
	"io/fs"
	"path"
	"slices"
	"strings"

	"fyne.io/fyne/v2"
)

// MapFSURI implements fyne.URI for a map[string]fs.FS
type MapFSURI struct {
	allFS map[string]fs.FS
	fsKey string // The key in the map (e.g., "local", "vfs1")
	path  string // The path within that fs.FS
}

func NewMapFSURI(allFS map[string]fs.FS, fsKey, p string) *MapFSURI {
	return &MapFSURI{
		allFS: allFS,
		fsKey: fsKey,
		path:  path.Clean(p),
	}
}

func (m *MapFSURI) Extension() string {
	return path.Ext(m.path)
}

func (m *MapFSURI) Name() string {
	if m.path == "." || m.path == "/" || m.path == "" {
		return m.fsKey
	}
	return path.Base(m.path)
}

func (m *MapFSURI) MimeType() string {
	return "application/octet-stream"
}

func (m *MapFSURI) Scheme() string {
	return "vfs"
}

func (m *MapFSURI) String() string {
	// Wir verwenden vfs:/host/path
	p := m.path
	if p == "." || p == "" {
		p = ""
	} else if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	return m.Scheme() + ":/" + m.fsKey + p
}

func (m *MapFSURI) Authority() string {
	return m.fsKey
}

func (m *MapFSURI) Path() string {
	return m.path
}

func (m *MapFSURI) Fragment() string {
	return ""
}

func (m *MapFSURI) Query() string {
	return ""
}

// MapFSListableURI implements fyne.ListableURI
type MapFSListableURI struct {
	*MapFSURI
}

func NewMapFSListableURI(allFS map[string]fs.FS, fsKey, p string) *MapFSListableURI {
	return &MapFSListableURI{
		MapFSURI: NewMapFSURI(allFS, fsKey, p),
	}
}

func (m *MapFSListableURI) List() ([]fyne.URI, error) {
	fsys, ok := m.allFS[m.fsKey]
	if !ok {
		return nil, fmt.Errorf("filesystem %s not found", m.fsKey)
	}

	// Use "." if path is empty to list root of the sub-filesystem
	p := m.path
	if p == "" {
		p = "."
	}

	entries, err := fs.ReadDir(fsys, p)
	if err != nil {
		return nil, err
	}

	// Sort: Directories first, then alphabetically
	slices.SortFunc(entries, func(a, b fs.DirEntry) int {
		if a.IsDir() && !b.IsDir() {
			return -1
		}
		if !a.IsDir() && b.IsDir() {
			return 1
		}
		if a.Name() < b.Name() {
			return -1
		}
		if a.Name() > b.Name() {
			return 1
		}
		return 0
	})

	res := make([]fyne.URI, 0, len(entries))
	for _, e := range entries {
		// Avoid joining if m.path is "." or empty to keep paths clean
		var childPath string
		if m.path == "." || m.path == "" {
			childPath = e.Name()
		} else {
			childPath = path.Join(m.path, e.Name())
		}

		if e.IsDir() {
			res = append(res, NewMapFSListableURI(m.allFS, m.fsKey, childPath))
		} else {
			res = append(res, NewMapFSURI(m.allFS, m.fsKey, childPath))
		}
	}
	return res, nil
}

// RootMapFSURI is a special URI representing the root (the map itself)
type RootMapFSURI struct {
	allFS map[string]fs.FS
}

func (r *RootMapFSURI) Extension() string { return "" }
func (r *RootMapFSURI) Name() string      { return "root" }
func (r *RootMapFSURI) MimeType() string  { return "inode/directory" }
func (r *RootMapFSURI) Scheme() string    { return "vfs" }
func (r *RootMapFSURI) String() string    { return "vfs:/" }
func (r *RootMapFSURI) Authority() string { return "" }
func (r *RootMapFSURI) Path() string      { return "/" }
func (r *RootMapFSURI) Fragment() string  { return "" }
func (r *RootMapFSURI) Query() string     { return "" }

func (r *RootMapFSURI) List() ([]fyne.URI, error) {
	keys := make([]string, 0, len(r.allFS))
	for k := range r.allFS {
		keys = append(keys, k)
	}
	slices.Sort(keys)

	res := make([]fyne.URI, 0, len(keys))
	for _, k := range keys {
		// Optimization: "local" is typically always a directory, but others are too in our context
		res = append(res, NewMapFSListableURI(r.allFS, k, "."))
	}
	return res, nil
}

// OpenReader opens a reader for the URI
func OpenReader(u fyne.URI, allFS map[string]fs.FS) (fyne.URIReadCloser, error) {
	mfs, ok := u.(*MapFSURI)
	if !ok {
		return nil, fmt.Errorf("not a MapFSURI")
	}

	fsys, ok := allFS[mfs.fsKey]
	if !ok {
		return nil, fmt.Errorf("filesystem %s not found", mfs.fsKey)
	}

	f, err := fsys.Open(mfs.path)
	if err != nil {
		return nil, err
	}

	read, ok := f.(io.ReadCloser)
	if !ok {
		// If it's just fs.File but not io.ReadCloser (unlikely for files)
		// we might need a wrapper, but usually fs.File is a ReadCloser.
		return nil, fmt.Errorf("file does not support reading")
	}

	return &mapFSReadCloser{ReadCloser: read, uri: u}, nil
}

type mapFSReadCloser struct {
	io.ReadCloser
	uri fyne.URI
}

func (m *mapFSReadCloser) URI() fyne.URI {
	return m.uri
}

func ParseURI(uriStr string, allFS map[string]fs.FS) (fyne.URI, error) {
	if uriStr == "vfs:/" || uriStr == "vfs:" {
		return NewRootURI(allFS), nil
	}
	if !strings.HasPrefix(uriStr, "vfs:/") {
		return nil, fmt.Errorf("invalid scheme: %s", uriStr)
	}

	trimmed := strings.TrimPrefix(uriStr, "vfs:/")
	parts := strings.SplitN(trimmed, "/", 2)
	host := parts[0]
	p := "."
	if len(parts) > 1 {
		p = parts[1]
	}
	if p == "" {
		p = "."
	}

	return NewURI(allFS, host, p)
}

func NewRootURI(allFS map[string]fs.FS) fyne.URI {
	return &RootMapFSURI{allFS: allFS}
}

func NewURI(allFS map[string]fs.FS, host, p string) (fyne.URI, error) {
	fsys, ok := allFS[host]
	if !ok {
		return nil, fmt.Errorf("filesystem %s not found", host)
	}

	// Optimization: If it is the root of a sub-filesystem, it is always a directory
	if p == "." || p == "" || p == "/" {
		return NewMapFSListableURI(allFS, host, p), nil
	}

	fi, err := fs.Stat(fsys, p)
	if err == nil && fi.IsDir() {
		return NewMapFSListableURI(allFS, host, p), nil
	}

	return NewMapFSURI(allFS, host, p), nil
}
