package assetmgr

import (
	"archive/zip"
	"fmt"
	"goMH/config"
	"goMH/core"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jlaffaye/ftp"
	"github.com/schollz/progressbar/v3"
)

type Manager struct {
	cfg *config.Config
}

func New(cfg *config.Config) (*Manager, error) {
	if err := os.MkdirAll(cfg.RootPath, 0755); err != nil {
		return nil, fmt.Errorf("failed to create root directory %s: %w", cfg.RootPath, err)
	}
	if err := os.MkdirAll(cfg.AssetsCachePath, 0755); err != nil {
		return nil, fmt.Errorf("failed to create cache directory %s: %w", cfg.AssetsCachePath, err)
	}
	return &Manager{cfg: cfg}, nil
}

func (m *Manager) Cfg() *config.Config {
	return m.cfg
}

func (m *Manager) DownloadToCache(assetName string) (string, error) {
	assetInfo, ok := m.cfg.AssetCatalog[assetName]
	if !ok {
		return "", fmt.Errorf("asset '%s' not found in catalog", assetName)
	}

	fileName := filepath.Base(assetInfo.URL)
	localCachePath := filepath.Join(m.cfg.AssetsCachePath, fileName)

	downloadMethod := strings.ToUpper(assetInfo.DownloadMethod)
	if downloadMethod == "" {
		downloadMethod = "HTTP"
	}

	var err error
	if downloadMethod == "HTTP" {
		_, err = m.DownloadHTTPWithProgress(assetInfo.URL, localCachePath)
	} else if downloadMethod == "FTP" {
		parsedURL, _ := url.Parse(assetInfo.URL)
		_, err = m.DownloadFTPWithProgress(parsedURL.Path, localCachePath)
	} else {
		return "", fmt.Errorf("unknown download method: %s", downloadMethod)
	}

	if err != nil {
		return "", fmt.Errorf("error downloading asset '%s' to cache: %w", assetName, err)
	}

	return localCachePath, nil
}

func (m *Manager) ProcessFromCache(assetName, cachePath string) error {
	assetInfo, ok := m.cfg.AssetCatalog[assetName]
	if !ok {
		return fmt.Errorf("asset '%s' not found in catalog", assetName)
	}

	finalDestPath := filepath.Join(m.cfg.RootPath, assetInfo.Destination)
	fileName := filepath.Base(assetInfo.URL)

	if err := os.MkdirAll(finalDestPath, 0755); err != nil {
		return fmt.Errorf("failed to create final destination directory %s: %w", finalDestPath, err)
	}

	switch assetInfo.Type {
	case "zip":
		if err := unzip(cachePath, finalDestPath); err != nil {
			return fmt.Errorf("error unpacking '%s': %w", fileName, err)
		}
	case "file":
		break
	default:
		return fmt.Errorf("unknown asset type: %s", assetInfo.Type)
	}

	fmt.Printf("Asset '%s' successfully processed from cache to '%s'.\n", assetName, finalDestPath)
	return nil
}

func (m *Manager) Get(assetName string) (string, error) {
	cachePath, err := m.DownloadToCache(assetName)
	if err != nil {
		return "", err
	}

	if err := m.ProcessFromCache(assetName, cachePath); err != nil {
		return "", err
	}

	assetInfo := m.cfg.AssetCatalog[assetName]
	return filepath.Join(m.cfg.RootPath, assetInfo.Destination), nil
}

func (m *Manager) DownloadFTPWithProgress(ftpPath, localPath string) (bool, error) {
	fileName := filepath.Base(ftpPath)

	if err := os.MkdirAll(filepath.Dir(localPath), 0755); err != nil {
		return false, fmt.Errorf("failed to create directory %s: %w", filepath.Dir(localPath), err)
	}

	c, err := ftp.Dial(m.cfg.FTP.Host, ftp.DialWithTimeout(10*time.Second))
	if err != nil {
		return false, fmt.Errorf("failed to connect to FTP: %w", err)
	}
	defer c.Quit()

	if err := c.Login(m.cfg.FTP.User, m.cfg.FTP.Pass); err != nil {
		return false, fmt.Errorf("FTP login error: %w", err)
	}

	remoteSize, err := c.FileSize(ftpPath)
	if err != nil {
		fmt.Printf("Warning: failed to get file size for '%s' on FTP: %v. Download will proceed without check.\n", fileName, err)
		remoteSize = -1
	}

	if fi, err := os.Stat(localPath); err == nil {
		if remoteSize > 0 && fi.Size() == remoteSize {
			fmt.Printf("File '%s' already exists and size matches. Skipping.\n", fileName)
			return true, nil
		}
		fmt.Printf("File '%s' exists, but size differs. Redownloading...\n", fileName)
	}

	resp, err := c.Retr(ftpPath)
	if err != nil {
		return false, fmt.Errorf("failed to start download from FTP: %w", err)
	}
	defer resp.Close()

	destFile, err := os.Create(localPath)
	if err != nil {
		return false, fmt.Errorf("failed to create local file: %w", err)
	}
	defer destFile.Close()

	bar := CreateProgressBar(remoteSize, fileName)
	if _, err := io.Copy(io.MultiWriter(destFile, bar), resp); err != nil {
		os.Remove(localPath)
		return false, fmt.Errorf("error during stream copy: %w", err)
	}

	return false, nil
}

func (m *Manager) DownloadHTTPWithProgress(httpURL, localPath string) (bool, error) {
	fileName := filepath.Base(httpURL)

	if err := os.MkdirAll(filepath.Dir(localPath), 0755); err != nil {
		return false, fmt.Errorf("failed to create directory %s: %w", filepath.Dir(localPath), err)
	}

	req, err := http.NewRequest("GET", httpURL, nil)
	if err != nil {
		return false, err
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return false, fmt.Errorf("bad status: %s", resp.Status)
	}

	remoteSize := resp.ContentLength

	if fi, err := os.Stat(localPath); err == nil {
		if remoteSize > 0 && fi.Size() == remoteSize {
			fmt.Printf("File '%s' already exists and size matches. Skipping.\n", fileName)
			return true, nil
		}
		fmt.Printf("File '%s' exists, but size differs. Redownloading...\n", fileName)
	}

	destFile, err := os.Create(localPath)
	if err != nil {
		return false, err
	}
	defer destFile.Close()

	bar := CreateProgressBar(remoteSize, fileName)
	if _, err := io.Copy(io.MultiWriter(destFile, bar), resp.Body); err != nil {
		os.Remove(localPath)
		return false, err
	}

	return false, nil
}

func (m *Manager) ListFTP(path string) ([]core.FTPEntry, error) {
	c, err := ftp.Dial(m.cfg.FTP.Host, ftp.DialWithTimeout(10*time.Second))
	if err != nil {
		return nil, err
	}
	defer c.Quit()

	if err := c.Login(m.cfg.FTP.User, m.cfg.FTP.Pass); err != nil {
		return nil, err
	}

	entries, err := c.List(path)
	if err != nil {
		return nil, err
	}

	result := make([]core.FTPEntry, len(entries))
	for i, e := range entries {
		result[i] = core.FTPEntry{
			Name: e.Name,
			Type: uint(e.Type),
		}
	}
	return result, nil
}

func (m *Manager) UnpackToFlatDir(assetName, cachePath, destDir string) error {
	tempExtractDir, err := os.MkdirTemp("", "unpack-check-*")
	if err != nil {
		return fmt.Errorf("failed to create temporary directory: %w", err)
	}
	defer os.RemoveAll(tempExtractDir)

	if err := unzip(cachePath, tempExtractDir); err != nil {
		return fmt.Errorf("error during initial unpack of '%s': %w", assetName, err)
	}

	entries, err := os.ReadDir(tempExtractDir)
	if err != nil {
		return fmt.Errorf("failed to read temporary directory: %w", err)
	}

	finalSourceDir := tempExtractDir
	if len(entries) == 1 && entries[0].IsDir() {
		finalSourceDir = filepath.Join(tempExtractDir, entries[0].Name())
	}

	return copyDirContents(finalSourceDir, destDir)
}

func CreateProgressBar(totalSize int64, description string) *progressbar.ProgressBar {
	return progressbar.NewOptions64(
		totalSize,
		progressbar.OptionSetDescription(fmt.Sprintf("Downloading %s", description)),
		progressbar.OptionSetWriter(os.Stderr),
		progressbar.OptionShowBytes(true),
		progressbar.OptionSetWidth(40),
		progressbar.OptionThrottle(100*time.Millisecond),
		progressbar.OptionShowCount(),
		progressbar.OptionOnCompletion(func() { fmt.Fprint(os.Stderr, "\n") }),
		progressbar.OptionSpinnerType(14),
		progressbar.OptionFullWidth(),
		progressbar.OptionClearOnFinish(),
	)
}

func unzip(src, dest string) error {
	r, err := zip.OpenReader(src)
	if err != nil {
		return err
	}
	defer r.Close()

	for _, f := range r.File {
		fpath := filepath.Join(dest, f.Name)
		if !strings.HasPrefix(fpath, filepath.Clean(dest)+string(os.PathSeparator)) {
			return fmt.Errorf("unsafe path in archive: %s", fpath)
		}

		if f.FileInfo().IsDir() {
			os.MkdirAll(fpath, os.ModePerm)
			continue
		}

		if err := os.MkdirAll(filepath.Dir(fpath), os.ModePerm); err != nil {
			return err
		}

		outFile, err := os.OpenFile(fpath, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, f.Mode())
		if err != nil {
			return err
		}

		rc, err := f.Open()
		if err != nil {
			outFile.Close()
			return err
		}

		_, err = io.Copy(outFile, rc)
		outFile.Close()
		rc.Close()

		if err != nil {
			return err
		}
	}
	return nil
}

func copyDirContents(src, dst string) error {
	return filepath.Walk(src, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}

		relPath, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		dstPath := filepath.Join(dst, relPath)

		if info.IsDir() {
			return os.MkdirAll(dstPath, info.Mode())
		}

		srcFile, err := os.Open(path)
		if err != nil {
			return err
		}
		defer srcFile.Close()

		dstFile, err := os.Create(dstPath)
		if err != nil {
			return err
		}
		defer dstFile.Close()

		_, err = io.Copy(dstFile, srcFile)
		return err
	})
}

func (m *Manager) ExtractFile(zipPath, pathInZip, destPath string) error {
	r, err := zip.OpenReader(zipPath)
	if err != nil {
		return err
	}
	defer r.Close()

	pathInZip = filepath.ToSlash(pathInZip)

	for _, f := range r.File {
		if filepath.ToSlash(f.Name) == pathInZip {
			rc, err := f.Open()
			if err != nil {
				return err
			}
			defer rc.Close()

			if err := os.MkdirAll(filepath.Dir(destPath), 0755); err != nil {
				return err
			}

			outFile, err := os.Create(destPath)
			if err != nil {
				return err
			}
			defer outFile.Close()

			_, err = io.Copy(outFile, rc)
			return err
		}
	}
	return fmt.Errorf("file '%s' not found in archive '%s'", pathInZip, zipPath)
}

func (m *Manager) PurgeAsset(assetName string) error {
	assetInfo, ok := m.cfg.AssetCatalog[assetName]
	if !ok {
		return nil
	}

	fileName := filepath.Base(assetInfo.URL)
	localCachePath := filepath.Join(m.cfg.AssetsCachePath, fileName)
	if _, err := os.Stat(localCachePath); err == nil {
		fmt.Printf("Deleting file from cache: %s\n", localCachePath)
		if err := os.Remove(localCachePath); err != nil {
			fmt.Printf("Warning: failed to delete file from cache %s: %v\n", localCachePath, err)
		}
	}

	if assetInfo.Destination != "" {
		finalDestPath := filepath.Join(m.cfg.RootPath, assetInfo.Destination)
		if _, err := os.Stat(finalDestPath); err == nil {
			fmt.Printf("Deleting destination directory: %s\n", finalDestPath)
			if err := os.RemoveAll(finalDestPath); err != nil {
				fmt.Printf("Warning: failed to delete destination directory %s: %v\n", finalDestPath, err)
			}
		}
	}

	return nil
}

// MakeFTPDir создает директорию на FTP-сервере.
func (m *Manager) MakeFTPDir(path string) error {
	c, err := ftp.Dial(m.cfg.FTP.Host, ftp.DialWithTimeout(10*time.Second))
	if err != nil {
		return fmt.Errorf("failed to connect to FTP: %w", err)
	}
	defer c.Quit()

	if err := c.Login(m.cfg.FTP.User, m.cfg.FTP.Pass); err != nil {
		return fmt.Errorf("FTP login error: %w", err)
	}

	err = c.MakeDir(path)
	// Ошибка 550 часто означает "уже существует", что для нас не является проблемой.
	if err != nil && !strings.HasPrefix(err.Error(), "550") {
		return fmt.Errorf("failed to create FTP directory '%s': %w", path, err)
	}
	return nil
}

// UploadFTPFile загружает данные из io.Reader в файл на FTP-сервере.
func (m *Manager) UploadFTPFile(path string, data io.Reader) error {
	c, err := ftp.Dial(m.cfg.FTP.Host, ftp.DialWithTimeout(10*time.Second))
	if err != nil {
		return fmt.Errorf("failed to connect to FTP: %w", err)
	}
	defer c.Quit()

	if err := c.Login(m.cfg.FTP.User, m.cfg.FTP.Pass); err != nil {
		return fmt.Errorf("FTP login error: %w", err)
	}

	return c.Stor(path, data)
}
