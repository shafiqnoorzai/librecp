package panel

import (
	"archive/tar"
	"compress/gzip"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// archiveSiteRoot writes a tar.gz of a website's document root to finalPath.
// Sockets, devices, named pipes and symlinks are skipped; only regular files
// and directories are archived, with paths relative to root.
func archiveSiteRoot(root, finalPath string) (int64, error) {
	tmpPath := finalPath + ".tmp"
	f, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return 0, err
	}
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	walkErr := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		// Skip sockets, devices, named pipes and symlinks; only archive regular files and folders.
		if info.Mode()&os.ModeSymlink != 0 || (!info.Mode().IsRegular() && !info.IsDir()) {
			return nil
		}
		hdr, err := tar.FileInfoHeader(info, "")
		if err != nil {
			return err
		}
		hdr.Name = filepath.ToSlash(rel)
		if info.IsDir() {
			hdr.Name += "/"
		}
		if err := tw.WriteHeader(hdr); err != nil {
			return err
		}
		if info.IsDir() {
			return nil
		}
		in, err := os.Open(path)
		if err != nil {
			return err
		}
		defer in.Close()
		_, err = io.Copy(tw, in)
		return err
	})
	if walkErr != nil {
		f.Close()
		_ = os.Remove(tmpPath)
		return 0, fmt.Errorf("archive website files: %w", walkErr)
	}
	if err := tw.Close(); err != nil {
		f.Close()
		_ = os.Remove(tmpPath)
		return 0, err
	}
	if err := gz.Close(); err != nil {
		f.Close()
		_ = os.Remove(tmpPath)
		return 0, err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return 0, err
	}
	if err := os.Rename(tmpPath, finalPath); err != nil {
		_ = os.Remove(tmpPath)
		return 0, err
	}
	info, _ := os.Stat(finalPath)
	size := int64(0)
	if info != nil {
		size = info.Size()
	}
	return size, nil
}
