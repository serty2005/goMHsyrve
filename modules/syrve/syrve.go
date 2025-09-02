package syrve

import (
	"archive/zip"
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"goMH/config"
	"goMH/core"
	"goMH/tui"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

var errUserChoseExit = errors.New("user chose to exit to the main menu")

type Module struct {
	Cfg *config.SyrveConfig
}

type discoveredInstallation struct {
	Brand     string
	Version   string
	Redaction string
	ExePath   string
	Found     bool
}

type availableVersionInfo struct {
	config.SyrveVersionInfo
	IsAvailableOnFTP bool
}

func (m *Module) ID() string       { return "Syrve" }
func (m *Module) MenuText() string { return "Syrve (Front, Back, Loyalty)" }

func (m *Module) Run(am core.AssetManager, wu core.WinUtils) error {
	m.Cfg = &am.Cfg().SyrveConfig

	tui.Info("Scanning for existing installations...")
	installed := m.detectInstallation(wu)
	if installed.Found {
		tui.SuccessF("Found installed version: %s %s %s", installed.Brand, installed.Redaction, installed.Version)
	} else {
		tui.Info("No existing installations found.")
	}

	return m.showSyrveMainMenu(am, wu, installed)
}

func (m *Module) showSyrveMainMenu(am core.AssetManager, wu core.WinUtils, installed discoveredInstallation) error {
	reader := bufio.NewReader(os.Stdin)
	for {
		tui.Title("\n--- Syrve Installation Menu ---")
		fmt.Println(" 1. Install Syrve BackOffice")
		fmt.Println(" 2. Install Syrve Front")
		fmt.Println(" 3. Install Syrve Loyalty (Card)")
		fmt.Println("\n 0. Back to Main Menu")
		fmt.Print("Your choice: ")

		choiceStr, _ := reader.ReadString('\n')
		choiceStr = strings.TrimSpace(choiceStr)

		var err error
		switch choiceStr {
		case "1":
			err = m.showBackOfficeMenu(am, wu, installed)
		case "2":
			err = m.runFrontInstallation(am, wu)
		case "3":
			err = m.runSyrveLoyaltyInstall(am, wu)
		case "0":
			return nil
		default:
			tui.Error("Invalid choice. Please try again.")
			time.Sleep(2 * time.Second)
			continue
		}

		if err != nil {
			if errors.Is(err, errUserChoseExit) {
				continue
			}
			tui.Error(fmt.Sprintf("\n--- An error occurred ---\n%v\n", err))
			fmt.Print("Press Enter to continue...")
			reader.ReadString('\n')
		}
	}
}

func (m *Module) showBackOfficeMenu(am core.AssetManager, wu core.WinUtils, installed discoveredInstallation) error {
	reader := bufio.NewReader(os.Stdin)
	type menuOption struct {
		Text   string
		Action func() error
	}
	var options []menuOption
	options = append(options, menuOption{
		Text:   "Standard Installation",
		Action: func() error { return m.runStandardInstall(am, wu, installed) },
	})
	if installed.Found {
		options = append(options, menuOption{
			Text:   "Portable Installation",
			Action: func() error { return m.runPortableInstall(am, wu) },
		})
	}
	tui.Title("\n--- BackOffice Installation Options ---")
	for i, opt := range options {
		fmt.Printf(" %d. %s\n", i+1, opt.Text)
	}
	fmt.Println("\n 0. Back to Syrve Menu")
	fmt.Print("Your choice: ")
	choiceStr, _ := reader.ReadString('\n')
	choice, err := strconv.Atoi(strings.TrimSpace(choiceStr))
	if err != nil || choice < 0 || choice > len(options) {
		return errors.New("invalid choice")
	}
	if choice == 0 {
		return errUserChoseExit
	}
	return options[choice-1].Action()
}

func (m *Module) detectInstallation(wu core.WinUtils) discoveredInstallation {
	searchPaths := []string{os.ExpandEnv("${ProgramFiles}\\iiko"), os.ExpandEnv("${ProgramFiles}\\Syrve")}
	for _, path := range searchPaths {
		foundExe, _ := wu.FindFileRecursive(path, "BackOffice.exe")
		if foundExe != "" {
			version, err := wu.GetFileVersion(foundExe)
			if err != nil {
				version = "Unknown"
			}
			var redaction, brand string
			lowerPath := strings.ToLower(foundExe)
			if strings.Contains(lowerPath, "\\rms\\") {
				redaction = "RMS"
			} else if strings.Contains(lowerPath, "\\chain\\") || strings.Contains(lowerPath, "\\hq\\") {
				redaction = "Chain"
			}
			if strings.Contains(lowerPath, "\\syrve\\") {
				brand = "Syrve"
			} else if strings.Contains(lowerPath, "\\iiko\\") {
				brand = "iiko"
			}
			return discoveredInstallation{Brand: brand, Version: version, Redaction: redaction, ExePath: foundExe, Found: true}
		}
	}
	return discoveredInstallation{Found: false}
}

// runStandardInstall выполняет стандартную установку.
func (m *Module) runStandardInstall(am core.AssetManager, wu core.WinUtils, installed discoveredInstallation) error {
	reader := bufio.NewReader(os.Stdin)

	versions, err := m.fetchVersions()
	if err != nil {
		return err
	}

	// Фильтруем версии, если что-то уже установлено
	var filteredVersions []config.SyrveVersionInfo
	if installed.Found {
		tui.InfoF("An existing installation was found (version %s). Displaying only newer or equal versions.", installed.Version)
		for _, version := range versions {
			if isVersionGreaterOrEqual(version.FullVersion, installed.Version) {
				filteredVersions = append(filteredVersions, version)
			}
		}

		if len(filteredVersions) == 0 {
			tui.Success("You already have the latest or a newer version installed. No updates available.")
			fmt.Println("\nPress Enter to return to the menu...")
			reader.ReadString('\n')
			return nil
		}
	} else {
		// Если ничего не установлено, показываем все версии
		filteredVersions = versions
	}

	availableVersions := make([]availableVersionInfo, len(filteredVersions))
	for i, v := range filteredVersions {
		availableVersions[i] = availableVersionInfo{SyrveVersionInfo: v, IsAvailableOnFTP: false}
	}

	selectedVersionInfo, err := m.selectVersionFromManifest(availableVersions, "BackOffice")
	if err != nil {
		return err
	}
	selectedVersion := selectedVersionInfo.SyrveVersionInfo

	var redaction, componentID string
	if len(selectedVersion.Redactions) == 1 {
		redaction = selectedVersion.Redactions[0]
		tui.InfoF("Auto-selecting the only available redaction: %s", redaction)
	} else {
		tui.Title("\n--- Select Redaction ---")
		for i, r := range selectedVersion.Redactions {
			fmt.Printf(" %d. %s\n", i+1, r)
		}
		fmt.Print("Your choice: ")
		redactionChoiceStr, _ := reader.ReadString('\n')
		redactionChoice, err := strconv.Atoi(strings.TrimSpace(redactionChoiceStr))
		if err != nil || redactionChoice < 1 || redactionChoice > len(selectedVersion.Redactions) {
			return errors.New("invalid redaction choice")
		}
		redaction = selectedVersion.Redactions[redactionChoice-1]
	}

	if redaction == "RMS" {
		componentID = "BackRMS"
	} else {
		componentID = "BackChain"
	}

	url := m.Cfg.StandardInstallURLTemplate
	url = strings.Replace(url, "{version}", selectedVersion.FullVersion, -1)
	url = strings.Replace(url, "{redaction}", redaction, -1)
	url = strings.Replace(url, "{component}", "BackOffice", -1)

	tui.InfoF("Downloading from: %s", url)
	installerPath := filepath.Join(am.Cfg().AssetsCachePath, filepath.Base(url))
	_, err = am.DownloadHTTPWithProgress(url, installerPath)
	if err != nil {
		return fmt.Errorf("failed to download installer: %w", err)
	}

	var installArgs []string
	for _, comp := range m.Cfg.Components {
		if comp.ID == componentID {
			installArgs = strings.Fields(comp.InstallArgs)
			break
		}
	}
	if len(installArgs) == 0 {
		return fmt.Errorf("install arguments for %s not found in config", componentID)
	}

	tui.InfoF("Starting silent installation with args: %v", installArgs)
	_, err = wu.RunCommand(installerPath, installArgs...)
	if err != nil {
		return fmt.Errorf("installer finished with an error: %w", err)
	}

	tui.Success("Syrve BackOffice has been successfully installed.")
	return nil
}

func (m *Module) runFrontInstallation(am core.AssetManager, wu core.WinUtils) error {
	versionsFromManifest, err := m.fetchVersions()
	if err != nil {
		return err
	}

	tui.Info("Checking FTP for available Front versions...")
	availableVersions, err := m.checkVersionsOnFTP(am, versionsFromManifest)
	if err != nil {
		tui.Warn(fmt.Sprintf("Could not check FTP: %v. Proceeding without availability info.", err))
		for _, v := range versionsFromManifest {
			availableVersions = append(availableVersions, availableVersionInfo{SyrveVersionInfo: v, IsAvailableOnFTP: false})
		}
	}

	selectedVersion, err := m.selectVersionFromManifest(availableVersions, "Front")
	if err != nil {
		return err
	}

	if selectedVersion.IsAvailableOnFTP {
		tui.Info("Version is available on FTP. Starting download...")
		parsedUrl, _ := url.Parse(m.Cfg.FrontInstallBaseURL)
		ftpPath := filepath.ToSlash(filepath.Join(parsedUrl.Path, selectedVersion.FullVersion, "Setup.Front.exe"))
		installerPath := filepath.Join(am.Cfg().AssetsCachePath, "Setup.Front.exe")

		if _, err := am.DownloadFTPWithProgress(ftpPath, installerPath); err != nil {
			return fmt.Errorf("failed to download installer from FTP: %w", err)
		}

		var installArgs []string
		for _, comp := range m.Cfg.Components {
			if comp.ID == "Front" {
				installArgs = strings.Fields(comp.InstallArgs)
				break
			}
		}
		if len(installArgs) == 0 {
			return errors.New("install arguments for Front not found in config")
		}

		tui.InfoF("Starting silent installation with args: %v", installArgs)
		_, err = wu.RunCommand(installerPath, installArgs...)
		if err != nil {
			return fmt.Errorf("installer finished with an error: %w", err)
		}
		tui.Success("Syrve Front has been successfully installed.")
	} else {
		tui.Warn("Installer not found on our FTP server.")
		tui.Warn("A request will be sent to the server administrators to add this version.")

		parsedUrl, _ := url.Parse(m.Cfg.FrontInstallBaseURL)
		ftpDirPath := filepath.ToSlash(filepath.Join(parsedUrl.Path, selectedVersion.FullVersion))
		markerFilePath := filepath.ToSlash(filepath.Join(ftpDirPath, "Setup.Front.exe.missing"))

		tui.InfoF("Creating FTP directory: %s", ftpDirPath)
		if err := am.MakeFTPDir(ftpDirPath); err != nil {
			return fmt.Errorf("failed to create directory on FTP server: %w", err)
		}

		tui.InfoF("Creating marker file: %s", markerFilePath)
		emptyFile := strings.NewReader("")
		if err := am.UploadFTPFile(markerFilePath, emptyFile); err != nil {
			return fmt.Errorf("failed to create marker file on FTP server: %w", err)
		}
		tui.Success("Request sent successfully. Please try again later or contact support.")
	}
	return nil
}

// runPortableInstall - ОБНОВЛЕННАЯ ЛОГИКА
func (m *Module) runPortableInstall(am core.AssetManager, wu core.WinUtils) error {
	reader := bufio.NewReader(os.Stdin)
	tui.Title("\n--- Select Redaction for Portable Install ---")
	fmt.Println(" 1. RMS")
	fmt.Println(" 2. Chain (HQ)")
	fmt.Print("Your choice: ")
	redactionChoice, _ := reader.ReadString('\n')
	var redaction string
	if strings.TrimSpace(redactionChoice) == "1" {
		redaction = "RMS"
	} else if strings.TrimSpace(redactionChoice) == "2" {
		redaction = "Chain"
	} else {
		return errors.New("invalid redaction choice")
	}

	versions, err := m.listPortableVersions(redaction)
	if err != nil {
		return err
	}
	if len(versions) == 0 {
		return fmt.Errorf("no portable versions found for %s", redaction)
	}

	tui.Title("\n--- Available Portable Versions ---")
	for i, v := range versions {
		fmt.Printf(" %d. %s\n", i+1, v.Version)
	}
	fmt.Print("Select version to install: ")
	versionChoiceStr, _ := reader.ReadString('\n')
	versionChoice, err := strconv.Atoi(strings.TrimSpace(versionChoiceStr))
	if err != nil || versionChoice < 1 || versionChoice > len(versions) {
		return errors.New("invalid version choice")
	}
	selectedVersion := versions[versionChoice-1]

	tui.InfoF("Downloading archive: %s", selectedVersion.ArchiveName)
	cachePath := filepath.Join(am.Cfg().AssetsCachePath, selectedVersion.ArchiveName)
	// Гарантируем очистку временного архива после выполнения функции
	defer os.Remove(cachePath)
	_, err = am.DownloadHTTPWithProgress(selectedVersion.URL, cachePath)
	if err != nil {
		return fmt.Errorf("failed to download portable archive: %w", err)
	}

	// 1. Анализ архива для поиска корневой папки
	tui.Info("Analyzing archive structure...")
	sourceRoot, err := findArchiveSourceRoot(cachePath, "BackOffice.exe")
	if err != nil {
		return err
	}
	if sourceRoot == "." || sourceRoot == "" {
		tui.Info("Application is in the archive root.")
	} else {
		tui.InfoF("Found application root in archive at: '%s'", sourceRoot)
	}

	// 2. Подготовка конечной директории
	destParentDir := filepath.Join(am.Cfg().RootPath, "SyrvePortable")
	destDir := filepath.Join(destParentDir, fmt.Sprintf("%s_%s", redaction, selectedVersion.Version))
	tui.InfoF("Unpacking directly to: %s", destDir)

	// Очищаем директорию перед распаковкой, если она уже существует
	if err := os.RemoveAll(destDir); err != nil {
		return fmt.Errorf("failed to clean up destination directory: %w", err)
	}
	if err := os.MkdirAll(destDir, 0755); err != nil {
		return fmt.Errorf("failed to create destination directory: %w", err)
	}

	// 3. Распаковка из поддиректории архива
	if err := unzipFromSubdir(cachePath, destDir, sourceRoot); err != nil {
		return fmt.Errorf("failed to unpack archive: %w", err)
	}

	// 4. Создание ярлыка
	desktopPath, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf("failed to get user home directory: %w", err)
	}
	desktopPath = filepath.Join(desktopPath, "Desktop")
	shortcutName := fmt.Sprintf("Syrve %s %s (Portable).lnk", redaction, selectedVersion.Version)
	shortcutPath := filepath.Join(desktopPath, shortcutName)
	targetPath := filepath.Join(destDir, "BackOffice.exe")

	tui.InfoF("Creating desktop shortcut: %s", shortcutName)
	if err := wu.CreateShortcut(shortcutPath, targetPath); err != nil {
		tui.Warn(fmt.Sprintf("Could not create shortcut: %v", err))
	}

	tui.Success("Portable version installed successfully.")
	return nil
}

func (m *Module) runSyrveLoyaltyInstall(am core.AssetManager, wu core.WinUtils) error {
	url := m.Cfg.SyrveLoyaltyURL
	if url == "" {
		return errors.New("syrve Loyalty URL is not defined in the configuration (syrve_loyalty_url)")
	}

	tui.Title("\n--- Installing Syrve Loyalty (Card) ---")
	tui.InfoF("Downloading from: %s", url)

	installerPath := filepath.Join(am.Cfg().AssetsCachePath, filepath.Base(url))
	_, err := am.DownloadHTTPWithProgress(url, installerPath)
	if err != nil {
		return fmt.Errorf("failed to download Syrve Loyalty installer: %w", err)
	}

	args := []string{"/install", "/passive"}

	tui.InfoF("Starting silent installation with args: %v", args)
	_, err = wu.RunCommand(installerPath, args...)
	if err != nil {
		return fmt.Errorf("syrve Loyalty installer finished with an error: %w", err)
	}

	tui.Success("Syrve Loyalty has been successfully installed.")
	return nil
}

func (m *Module) fetchVersions() ([]config.SyrveVersionInfo, error) {
	url := m.Cfg.VersionsManifestURL
	if url == "" {
		return nil, errors.New("versions_manifest_url is not defined in the configuration")
	}
	tui.InfoF("Fetching version manifest from %s...", url)
	resp, err := http.Get(url)
	if err != nil {
		return nil, fmt.Errorf("failed to download version manifest: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("failed to download version manifest, server returned status: %s", resp.Status)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read manifest response body: %w", err)
	}
	var versions []config.SyrveVersionInfo
	if err := json.Unmarshal(body, &versions); err != nil {
		return nil, fmt.Errorf("failed to parse version manifest JSON: %w", err)
	}
	sort.Slice(versions, func(i, j int) bool {
		return versions[i].FullVersion > versions[j].FullVersion
	})
	return versions, nil
}

func (m *Module) checkVersionsOnFTP(am core.AssetManager, versions []config.SyrveVersionInfo) ([]availableVersionInfo, error) {
	parsedUrl, err := url.Parse(m.Cfg.FrontInstallBaseURL)
	if err != nil {
		return nil, fmt.Errorf("invalid front_install_base_url: %w", err)
	}
	ftpPath := parsedUrl.Path

	entries, err := am.ListFTP(ftpPath)
	if err != nil {
		return nil, err
	}

	ftpDirs := make(map[string]bool)
	for _, entry := range entries {
		if entry.Type == 1 { // 1 = Directory
			ftpDirs[entry.Name] = true
		}
	}

	result := make([]availableVersionInfo, len(versions))
	for i, v := range versions {
		result[i] = availableVersionInfo{
			SyrveVersionInfo: v,
			IsAvailableOnFTP: ftpDirs[v.FullVersion],
		}
	}

	return result, nil
}

func (m *Module) selectVersionFromManifest(versions []availableVersionInfo, componentName string) (availableVersionInfo, error) {
	reader := bufio.NewReader(os.Stdin)
	tui.Title(fmt.Sprintf("\n--- Select Syrve %s Version ---", componentName))
	if componentName == "Front" {
		tui.Info("Versions marked with (+) are available for immediate installation.")
	}

	for i, v := range versions {
		availText := ""
		if v.IsAvailableOnFTP {
			availText = tui.ColorGreen + " (+)" + tui.ColorReset
		}
		fmt.Printf(" %d. %s%s\n", i+1, v.DisplayVersion, availText)
	}
	fmt.Println("\n 0. Back to Syrve Menu")
	fmt.Print("Your choice: ")
	choiceStr, _ := reader.ReadString('\n')
	choice, err := strconv.Atoi(strings.TrimSpace(choiceStr))
	if err != nil || choice < 1 || choice > len(versions) {
		if choice == 0 {
			return availableVersionInfo{}, errUserChoseExit
		}
		return availableVersionInfo{}, errors.New("invalid version choice")
	}
	return versions[choice-1], nil
}

type portableVersion struct {
	Version     string
	ArchiveName string
	URL         string
}

// isVersionGreaterOrEqual сравнивает две строки с версиями (например, "9.3.4018.0").
// Возвращает true, если v1 больше или равна v2.
func isVersionGreaterOrEqual(v1, v2 string) bool {
	parts1 := strings.Split(v1, ".")
	parts2 := strings.Split(v2, ".")

	len1 := len(parts1)
	len2 := len(parts2)
	minLen := len1
	if len2 < minLen {
		minLen = len2
	}

	for i := 0; i < minLen; i++ {
		num1, err1 := strconv.Atoi(parts1[i])
		num2, err2 := strconv.Atoi(parts2[i])

		// Если какая-то часть версии не является числом, считаем ее меньше.
		if err1 != nil || err2 != nil {
			return false
		}

		if num1 > num2 {
			return true
		}
		if num1 < num2 {
			return false
		}
		// Если части равны, переходим к следующей.
	}

	// Если все общие части равны (например, "9.3" и "9.3.4"),
	// более длинная версия считается большей.
	return len1 >= len2
}

func (m *Module) listPortableVersions(redaction string) ([]portableVersion, error) {
	tui.InfoF("Fetching available portable versions for %s from %s", redaction, m.Cfg.PortableInstallBaseURL)
	resp, err := http.Get(m.Cfg.PortableInstallBaseURL)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	re := regexp.MustCompile(fmt.Sprintf(`href="((?i)%sSOffice(\d+)\.zip)"`, redaction))
	matches := re.FindAllStringSubmatch(string(body), -1)
	var versions []portableVersion
	for _, match := range matches {
		if len(match) == 3 {
			numStr := match[2]
			versionStr := string(numStr[0]) + "." + string(numStr[1]) + "." + string(numStr[2:])
			versions = append(versions, portableVersion{Version: versionStr, ArchiveName: match[1], URL: m.Cfg.PortableInstallBaseURL + match[1]})
		}
	}
	sort.Slice(versions, func(i, j int) bool {
		return versions[i].Version > versions[j].Version
	})
	return versions, nil
}

// findArchiveSourceRoot ищет корневую директорию приложения внутри архива.
// Возвращает относительный путь до этой директории.
func findArchiveSourceRoot(archivePath, targetFile string) (string, error) {
	r, err := zip.OpenReader(archivePath)
	if err != nil {
		return "", fmt.Errorf("failed to open archive: %w", err)
	}
	defer r.Close()

	for _, f := range r.File {
		// Используем нечувствительное к регистру сравнение, чтобы найти целевой файл.
		if strings.EqualFold(filepath.Base(f.Name), targetFile) {
			// Нашли! Корневая папка - это директория, в которой он лежит.
			dir := filepath.Dir(f.Name)
			return filepath.ToSlash(dir), nil
		}
	}

	return "", fmt.Errorf("target file '%s' not found in archive", targetFile)
}

// unzipFromSubdir распаковывает содержимое определенной поддиректории из архива.
func unzipFromSubdir(src, dest, subdir string) error {
	r, err := zip.OpenReader(src)
	if err != nil {
		return err
	}
	defer r.Close()

	// Нормализуем путь к поддиректории для сравнения.
	// Если subdir - это корень (.), то префикс должен быть пустым.
	var prefix string
	if subdir != "." && subdir != "" {
		prefix = subdir + "/"
	} else {
		prefix = ""
	}

	for _, f := range r.File {
		// Проверяем, находится ли файл в нужной нам поддиректории (нечувствительно к регистру).
		if len(f.Name) < len(prefix) || !strings.EqualFold(f.Name[:len(prefix)], prefix) {
			continue
		}

		// Вычисляем относительный путь файла внутри поддиректории
		relativePath := f.Name[len(prefix):]
		if relativePath == "" {
			continue // Пропускаем саму запись о директории
		}

		finalPath := filepath.Join(dest, relativePath)

		// Защита от "Zip Slip"
		if !strings.HasPrefix(finalPath, filepath.Clean(dest)+string(os.PathSeparator)) {
			return fmt.Errorf("unsafe path in archive: %s", finalPath)
		}

		if f.FileInfo().IsDir() {
			os.MkdirAll(finalPath, os.ModePerm)
			continue
		}

		if err := os.MkdirAll(filepath.Dir(finalPath), os.ModePerm); err != nil {
			return err
		}

		outFile, err := os.OpenFile(finalPath, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, f.Mode())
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
