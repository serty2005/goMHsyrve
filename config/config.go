package config

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
)

// SyrveVersionInfo представляет одну запись из файла manifest.json.
type SyrveVersionInfo struct {
	FullVersion    string   `json:"full_version"`
	DisplayVersion string   `json:"display_version"`
	Redactions     []string `json:"redactions"`
	Recommended    bool     `json:"recommended"`
}

// SyrveComponent описывает один из компонентов дистрибутива (Front, BackRMS, BackChain).
type SyrveComponent struct {
	ID          string `json:"id"`
	MenuText    string `json:"menu_text"`
	InstallArgs string `json:"install_args"`
}

// SyrveConfig содержит все настройки, связанные с установкой Syrve.
type SyrveConfig struct {
	StandardInstallURLTemplate string           `json:"standard_install_url_template"`
	PortableInstallBaseURL     string           `json:"portable_install_base_url"`
	FrontInstallBaseURL        string           `json:"front_install_base_url"`
	SyrveLoyaltyURL            string           `json:"syrve_loyalty_url"`
	VersionsManifestURL        string           `json:"versions_manifest_url"`
	FrontHttpCheckURLTemplate  string           `json:"front_http_check_url_template"`
	Components                 []SyrveComponent `json:"components"`
}

// MaintenanceConfig содержит настройки для утилит обслуживания.
type MaintenanceConfig struct {
	TempPaths         []string `json:"TempPaths"`
	LogCollectorPaths []string `json:"LogCollectorPaths"`
}

type TeamViewerConfig struct {
	ShortURL string `json:"ShortURL"`
	ApiURL   string `json:"ApiURL"`
}

type FTPConfig struct {
	Host string `json:"host"`
	User string `json:"user"`
	Pass string `json:"pass"`
}

// Config - корневая структура конфигурации.
type Config struct {
	RootPath          string               `json:"root_path"`
	AssetsCachePath   string               `json:"assets_cache_path"`
	Modules           []ModuleDef          `json:"modules"`
	AssetCatalog      map[string]AssetInfo `json:"asset_catalog"`
	FTP               FTPConfig            `json:"ftp_config"`
	SyrveConfig       SyrveConfig          `json:"syrve_config"`
	MaintenanceConfig MaintenanceConfig    `json:"MaintenanceConfig"`
	TeamViewerConfig  TeamViewerConfig     `json:"TeamViewerConfig"`
}

type ModuleDef struct {
	ID string `json:"id"`
}

type AssetInfo struct {
	URL            string `json:"url"`
	Type           string `json:"type"`
	Destination    string `json:"destination"`
	DownloadMethod string `json:"download_method"`
}

// LoadConfig загружает конфигурацию из файла или по URL
func LoadConfig(pathOrURL string) (*Config, error) {
	var data []byte
	var err error

	if strings.HasPrefix(pathOrURL, "http://") || strings.HasPrefix(pathOrURL, "https://") {
		fmt.Printf("Loading configuration from URL: %s\n", pathOrURL)
		resp, errHttp := http.Get(pathOrURL)
		if errHttp != nil {
			return nil, fmt.Errorf("error loading configuration via HTTP: %w", errHttp)
		}
		defer resp.Body.Close()
		data, err = io.ReadAll(resp.Body)
	} else {
		fmt.Printf("Reading local configuration file: %s\n", pathOrURL)
		data, err = os.ReadFile(pathOrURL)
	}

	if err != nil {
		return nil, fmt.Errorf("failed to get configuration data: %w", err)
	}

	var cfg Config
	if err := json.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("error parsing configuration JSON: %w", err)
	}

	return &cfg, nil
}
