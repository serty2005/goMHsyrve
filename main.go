package main

import (
	"flag"
	"fmt"
	"goMH/assetmgr"
	"goMH/config"
	"goMH/core"
	"goMH/modules/remoteaccess"
	"goMH/modules/serviceutils"
	"goMH/modules/syrve"
	"goMH/tui"
	"goMH/winutils"
	"io"
	"net/http"

	"log"
	"os"
)

type RealWinUtils struct{}

func (rw *RealWinUtils) RunCommand(name string, args ...string) (string, error) {
	return winutils.RunCommand(name, args...)
}
func (rw *RealWinUtils) ServiceExists(serviceName string) (bool, error) {
	return winutils.ServiceExists(serviceName)
}
func (rw *RealWinUtils) AddDefenderExclusion(path string) error {
	return winutils.AddDefenderExclusion(path)
}
func (rw *RealWinUtils) SetServiceTriggers(serviceName string, triggers []string) error {
	return winutils.SetServiceTriggers(serviceName, triggers)
}
func (rw *RealWinUtils) Is64BitOS() bool {
	return winutils.Is64BitOS()
}
func (rw *RealWinUtils) GetComPorts() ([]string, error) {
	return winutils.GetComPorts()
}
func (rw *RealWinUtils) GetScanners() ([]core.ScannerInfo, error) {
	internalScanners, err := winutils.GetScanners()
	if err != nil {
		return nil, err
	}
	publicScanners := make([]core.ScannerInfo, 0, len(internalScanners))
	for _, scanner := range internalScanners {
		publicScanners = append(publicScanners, core.ScannerInfo{
			Port:        scanner.Port,
			Caption:     scanner.Caption,
			PNPDeviceID: scanner.PNPDeviceID,
		})
	}
	return publicScanners, nil
}
func (rw *RealWinUtils) IsProcessRunning(processName string) (bool, error) {
	return winutils.IsProcessRunning(processName)
}
func (rw *RealWinUtils) CreateScheduledTask(taskName, executablePath, workingDir string) error {
	return winutils.CreateScheduledTask(taskName, executablePath, workingDir)
}
func (rw *RealWinUtils) RunCommandWithEnv(env map[string]string, name string, args ...string) (string, error) {
	return winutils.RunCommandWithEnv(env, name, args...)
}
func (rw *RealWinUtils) GetFileVersion(filePath string) (string, error) {
	return winutils.GetFileVersion(filePath)
}
func (rw *RealWinUtils) ListArchiveContents(archivePath string) ([]string, error) {
	return winutils.ListArchiveContents(archivePath)
}
func (rw *RealWinUtils) FindFileRecursive(root, pattern string) (string, error) {
	return winutils.FindFileRecursive(root, pattern)
}
func (rw *RealWinUtils) GetStartupFolders() (string, string, error) {
	return winutils.GetStartupFolders()
}
func (rw *RealWinUtils) DeleteFile(path string) error {
	return winutils.DeleteFile(path)
}
func (rw *RealWinUtils) CleanDirectory(path string) error {
	return winutils.CleanDirectory(path)
}
func (rw *RealWinUtils) FindScheduledTaskByPath(exePath string) (string, error) {
	return winutils.FindScheduledTaskByPath(exePath)
}
func (rw *RealWinUtils) DeleteScheduledTaskByName(taskName string) error {
	return winutils.DeleteScheduledTaskByName(taskName)
}
func (rw *RealWinUtils) GetServiceStatus(serviceName string) (string, error) {
	return winutils.GetServiceStatus(serviceName)
}
func (rw *RealWinUtils) CreateShortcut(shortcutPath, targetPath string) error {
	return winutils.CreateShortcut(shortcutPath, targetPath)
}

// getConfigPath определяет, какой путь к конфигурации использовать:
// из флага, локальный или удаленный.
func getConfigPath(configFlag *string) (string, error) {
	const defaultConfigName = "config.json"
	const remoteConfigURL = "http://176.98.191.43/installer/config.json"

	// Проверяем, был ли флаг изменен пользователем
	flagWasSet := false
	flag.Visit(func(f *flag.Flag) {
		if f.Name == "config" {
			flagWasSet = true
		}
	})

	// Если флаг был явно задан (даже если он равен "config.json"), используем его значение
	if flagWasSet {
		tui.InfoF("Using configuration from argument: %s", *configFlag)
		return *configFlag, nil
	}

	// Флаг не был задан, проверяем наличие config.json рядом с exe
	if _, err := os.Stat(defaultConfigName); err == nil {
		tui.InfoF("Found local configuration file: %s", defaultConfigName)
		return defaultConfigName, nil
	}

	// Локального файла нет, скачиваем с удаленного ресурса
	tui.Warn(fmt.Sprintf("Local %s not found. Attempting to download configuration from %s", defaultConfigName, remoteConfigURL))

	resp, err := http.Get(remoteConfigURL)
	if err != nil {
		return "", fmt.Errorf("failed to execute request to download configuration: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("server returned an error while downloading configuration: %s", resp.Status)
	}

	// Создаем временный файл для хранения конфигурации
	tempFile, err := os.CreateTemp("", "config-*.json")
	if err != nil {
		return "", fmt.Errorf("failed to create temporary file for configuration: %w", err)
	}
	defer tempFile.Close()

	_, err = io.Copy(tempFile, resp.Body)
	if err != nil {
		return "", fmt.Errorf("failed to write configuration to temporary file: %w", err)
	}

	tui.Success("Configuration successfully downloaded from remote server.")
	return tempFile.Name(), nil
}

func main() {
	// 0. Обработка аргументов командной строки
	configPathFlag := flag.String("config", "config.json", "Path to the configuration file (local or URL)")
	flag.Parse()

	// 1. Проверка прав администратора
	if !winutils.IsAdmin() {
		tui.Error("Error: Administrator rights are required to run this utility.")
		tui.Error("Please run this program as an Administrator.")
		fmt.Println("\nPress Enter to exit...")
		fmt.Scanln()
		os.Exit(1)
	}
	tui.Success("Application started with administrator privileges.")

	// 2. Получение пути к конфигурации (новая логика)
	finalConfigPath, err := getConfigPath(configPathFlag)
	if err != nil {
		log.Fatalf("Critical error: failed to determine configuration source: %v", err)
	}

	// 3. Загрузка конфигурации
	cfg, err := config.LoadConfig(finalConfigPath)
	if err != nil {
		log.Fatalf("Critical error: failed to load configuration: %v", err)
	}

	// 4. Инициализация менеджера ресурсов
	assetManager, err := assetmgr.New(cfg)
	if err != nil {
		log.Fatalf("Critical error: failed to initialize asset manager: %v", err)
	}

	// Создаём реальный объект утилит
	RealWinUtils := &RealWinUtils{}

	// 5. Регистрация всех доступных модулей
	// map хранит core.Installer
	registeredModules := map[string]core.Installer{
		"Syrve":        &syrve.Module{},
		"RemoteAccess": &remoteaccess.Module{},
		"ServiceUtils": &serviceutils.Module{},
	}

	// 6. Основной цикл меню
	for {
		var availableModules []tui.Installer
		for _, modDef := range cfg.Modules {
			if module, ok := registeredModules[modDef.ID]; ok {
				availableModules = append(availableModules, module)
			}
		}

		if len(availableModules) == 0 {
			log.Fatal("No available modules defined in the configuration.")
		}

		selected, err := tui.ShowMenu(availableModules)
		if err != nil {
			tui.Info("Exiting the program.")
			os.Exit(0)
		}

		selectedModule := selected.(core.Installer)

		err = selectedModule.Run(assetManager, RealWinUtils)
		if err != nil {
			tui.Error(fmt.Sprintf("\n--- OPERATION FINISHED WITH AN ERROR ---\n%v\n---------------------------------------\n", err))
		} else {
			tui.Success("\n--- Operation completed successfully. ---")
		}

		fmt.Println("\nPress Enter to return to the main menu...")
		fmt.Scanln()
	}
}
