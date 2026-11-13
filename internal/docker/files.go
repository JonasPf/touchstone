package docker

import (
	"archive/tar"
	"bytes"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/moby/patternmatcher"
	"github.com/moby/patternmatcher/ignorefile"
)

// File is one file to copy into a container, at a path relative to the target folder.
type File struct {
	Path string
	Mode fs.FileMode
	Data []byte
	Link string // symlink target; Data is unused when set
}

// DirFiles lists the files under dir, with paths prefixed by prefix.
func DirFiles(dir, prefix string) ([]File, error) {
	var files []File
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		f := File{Path: filepath.ToSlash(filepath.Join(prefix, rel))}
		info, err := d.Info()
		if err != nil {
			return err
		}
		f.Mode = info.Mode().Perm()
		if d.Type()&fs.ModeSymlink != 0 {
			f.Link, err = os.Readlink(path)
		} else if d.Type().IsRegular() {
			f.Data, err = os.ReadFile(path)
		} else {
			return nil // sockets, devices: skip
		}
		f.Mode |= 0o200 // the container user must be able to change its copy
		files = append(files, f)
		return err
	})
	return files, err
}

// Tar packs files into a tar archive.
func Tar(files []File) []byte {
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for _, f := range files {
		h := &tar.Header{Name: f.Path, Mode: int64(f.Mode.Perm()), Size: int64(len(f.Data)), Typeflag: tar.TypeReg}
		if f.Link != "" {
			h.Typeflag, h.Linkname, h.Size = tar.TypeSymlink, f.Link, 0
		}
		// Writes to a bytes.Buffer cannot fail.
		_ = tw.WriteHeader(h)
		if f.Link == "" {
			_, _ = tw.Write(f.Data)
		}
	}
	_ = tw.Close()
	return buf.Bytes()
}

// ContextTar packs dir as a build context, leaving out paths matched by its .dockerignore
// and touchstone's own .touchstone folder, and adds extra at the root.
func ContextTar(dir string, extra File) ([]byte, error) {
	var patterns []string
	if f, err := os.Open(filepath.Join(dir, ".dockerignore")); err == nil {
		patterns, err = ignorefile.ReadAll(f)
		f.Close()
		if err != nil {
			return nil, err
		}
	}
	pm, err := patternmatcher.New(append(patterns, ".touchstone"))
	if err != nil {
		return nil, err
	}
	all, err := DirFiles(dir, "")
	if err != nil {
		return nil, err
	}
	var keep []File
	for _, f := range all {
		if ignored, err := pm.MatchesOrParentMatches(f.Path); err != nil {
			return nil, err
		} else if !ignored {
			keep = append(keep, f)
		}
	}
	return Tar(append(keep, extra)), nil
}
