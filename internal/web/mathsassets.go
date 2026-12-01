// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web

import (
	"bytes"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"io/fs"
	"net/http"
	"path"
	"slices"
	"time"
)

// The maths files' route, and the stylesheet among them that a page
// showing maths links, which loads the others by their names.
const (
	mathsRoute      = "GET /static/maths/{set}/{file}"
	mathsPrefix     = "/static/maths/"
	mathsStylesheet = "temml.css"
)

// mathsFile is one file a page showing maths loads, as served.
type mathsFile struct {
	data        []byte
	contentType string
}

// mathsAssets are the files a page showing maths loads, served at
// /static/maths/<set>/<name>, where set names this set of files: the
// first 16 hex digits of a SHA-256 over every file, so that a set that
// changes in any byte is served at a new address, and each file is kept
// for good.
type mathsAssets struct {
	set   string
	files map[string]mathsFile
	// integrity is the stylesheet's Subresource Integrity value.
	integrity string
}

// newMathsAssets returns the files of fsys, the maths library's assets,
// read at start. A file of a type it does not serve, or one it cannot
// read, is an error: the files are compiled into Pisati.
func newMathsAssets(fsys fs.FS) (*mathsAssets, error) {
	names, err := fs.Glob(fsys, "*")
	if err != nil {
		return nil, fmt.Errorf("the maths files cannot be listed: %w", err)
	}
	slices.Sort(names)
	m := &mathsAssets{files: make(map[string]mathsFile, len(names))}
	var all []byte
	for _, name := range names {
		data, err := fs.ReadFile(fsys, name)
		if err != nil {
			return nil, fmt.Errorf("the maths file %s cannot be read: %w", name, err)
		}
		ct, ok := mathsContentType(name)
		if !ok {
			return nil, fmt.Errorf("the maths file %s is of a type Pisati does not serve", name)
		}
		m.files[name] = mathsFile{data: data, contentType: ct}
		// Each name and file with its length first, so that no two sets
		// write the same bytes.
		for _, part := range [][]byte{[]byte(name), data} {
			all = binary.BigEndian.AppendUint64(all, uint64(len(part)))
			all = append(all, part...)
		}
	}
	css, ok := m.files[mathsStylesheet]
	if !ok {
		return nil, fmt.Errorf("the maths files hold no %s", mathsStylesheet)
	}
	sum := sha256.Sum256(all)
	m.set = hex.EncodeToString(sum[:])[:16]
	digest := sha512.Sum384(css.data)
	m.integrity = "sha384-" + base64.StdEncoding.EncodeToString(digest[:])
	return m, nil
}

// mathsContentType returns the Content-Type a maths file named name is
// served with, and whether it is of a type served at all.
func mathsContentType(name string) (string, bool) {
	switch path.Ext(name) {
	case ".css":
		return "text/css; charset=utf-8", true
	case ".woff2":
		return "font/woff2", true
	case ".svg":
		return "image/svg+xml", true
	}
	return "", false
}

// stylesheet returns the tag of the maths stylesheet, as the layout
// writes it, with its integrity.
func (m *mathsAssets) stylesheet() asset {
	return asset{url: mathsPrefix + m.set + "/" + mathsStylesheet, integrity: m.integrity}
}

// handler serves the maths files of this set, by the route's {set} and
// {file}, each with its own Content-Type and kept for good: immutable,
// since a changed file is served under a new set. Every other set or
// file is answered by miss, with no Cache-Control of its own, which the
// cache policy decides as for any 404.
func (m *mathsAssets) handler(miss http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f, ok := m.files[r.PathValue("file")]
		if r.PathValue("set") != m.set || !ok {
			miss.ServeHTTP(w, r)
			return
		}
		h := w.Header()
		h.Set("Content-Type", f.contentType)
		h.Set("Cache-Control", immutable)
		http.ServeContent(w, r, r.PathValue("file"), time.Time{}, bytes.NewReader(f.data))
	})
}
