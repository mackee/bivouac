// Package buildctx packages a build context directory (Dockerfile + application
// files) into the zip archive format AWS Lambda MicroVMs expects for
// CreateMicrovmImage's code artifact.
package buildctx

import (
	"archive/zip"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// skipDirs are directories never worth shipping to the image build.
var skipDirs = map[string]bool{
	".git":         true,
	".bivouac":     true,
	"node_modules": true,
}

// WriteZip walks dir and writes every regular file (except skipDirs) into w
// as a zip archive with paths relative to dir. dockerfilePath must exist
// within dir.
func WriteZip(w io.Writer, dir, dockerfilePath string) error {
	absDockerfile := filepath.Join(dir, dockerfilePath)
	if _, err := os.Stat(absDockerfile); err != nil {
		return fmt.Errorf("dockerfile %s not found: %w", absDockerfile, err)
	}

	zw := zip.NewWriter(w)

	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}

		if d.IsDir() {
			if skipDirs[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}

		return addFile(zw, path, filepath.ToSlash(rel))
	})
	if err != nil {
		zw.Close()
		return fmt.Errorf("package build context %s: %w", dir, err)
	}

	if err := zw.Close(); err != nil {
		return fmt.Errorf("finalize zip archive: %w", err)
	}
	return nil
}

func addFile(zw *zip.Writer, srcPath, zipPath string) error {
	info, err := os.Stat(srcPath)
	if err != nil {
		return err
	}

	header, err := zip.FileInfoHeader(info)
	if err != nil {
		return err
	}
	header.Name = zipPath
	header.Method = zip.Deflate

	dest, err := zw.CreateHeader(header)
	if err != nil {
		return err
	}

	src, err := os.Open(srcPath)
	if err != nil {
		return err
	}
	defer src.Close()

	if _, err := io.Copy(dest, src); err != nil {
		return fmt.Errorf("write %s to archive: %w", srcPath, err)
	}
	return nil
}

// ValidateRelativeDockerfile normalizes and checks a user-supplied Dockerfile
// path is not attempting to escape the build context directory.
func ValidateRelativeDockerfile(p string) (string, error) {
	clean := filepath.Clean(p)
	if filepath.IsAbs(clean) || strings.HasPrefix(clean, "..") {
		return "", fmt.Errorf("dockerfile path %q must be relative to the build context directory", p)
	}
	return clean, nil
}
