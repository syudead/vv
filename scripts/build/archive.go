package main

import (
	"archive/zip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
)

// zipDir preserves the root folder name and removes partial archives on failure.
func zipDir(root, out string) error {
	temp, err := os.CreateTemp(filepath.Dir(out), filepath.Base(out)+".*.part")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(temp.Name()) }()
	writer := zipArchive{zip.NewWriter(temp)}
	base := filepath.Base(root)
	walkErr := filepath.WalkDir(root, func(name string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, name)
		if err != nil {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		archiveName := path.Join(base, filepath.ToSlash(rel))
		if entry.IsDir() {
			return writer.add(archiveName+"/", info, nil)
		}
		source, err := os.Open(name)
		if err != nil {
			return err
		}
		defer func() { _ = source.Close() }()
		return writer.add(archiveName, info, source)
	})
	if err := errors.Join(walkErr, writer.Close()); err != nil {
		_ = temp.Close()
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	// CreateTemp uses 0600; make the distribution readable.
	if err := os.Chmod(temp.Name(), 0o644); err != nil {
		return err
	}
	return os.Rename(temp.Name(), out)
}

type zipArchive struct{ *zip.Writer }

func (z zipArchive) add(name string, info fs.FileInfo, source io.Reader) error {
	header, err := zip.FileInfoHeader(info)
	if err != nil {
		return err
	}
	header.Name = name
	if source == nil {
		_, err := z.CreateHeader(header)
		return err
	}
	header.Method = zip.Deflate
	dest, err := z.CreateHeader(header)
	if err != nil {
		return err
	}
	_, err = io.Copy(dest, source)
	return err
}

func requireFound(archive string, want map[string]string, found map[string]bool) error {
	for inner := range want {
		if !found[inner] {
			return fmt.Errorf("%s に %s がありません", filepath.Base(archive), inner)
		}
	}
	return nil
}

func writeFile(target string, source io.Reader, mode os.FileMode) error {
	out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, source); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}
