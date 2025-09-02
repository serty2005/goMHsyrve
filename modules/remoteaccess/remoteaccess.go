package remoteaccess

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"goMH/core"
	"goMH/tui"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

type Module struct{}

func (m *Module) ID() string { return "RemoteAccess" }
func (m *Module) MenuText() string {
	return "Install Remote Access Tools (TV, LM, Getad)"
}

type remoteComponent struct {
	ID             string
	Name           string
	ServiceName    string
	IsInstalled    bool
	AllowReinstall bool
	InstallFunc    func(am core.AssetManager, wu core.WinUtils) error
}

func (m *Module) Run(am core.AssetManager, wu core.WinUtils) error {
	components := []*remoteComponent{
		{ID: "1", Name: "TeamViewer", ServiceName: "TeamViewer", InstallFunc: m.installTeamViewer, AllowReinstall: false},
		{ID: "2", Name: "LiteManager", ServiceName: "ROMService", InstallFunc: m.installLiteManager, AllowReinstall: false},
		{ID: "3", Name: "Getad Agent", ServiceName: "MH_Getad", InstallFunc: m.installGetad, AllowReinstall: true},
	}

	reader := bufio.NewReader(os.Stdin)

	for {
		tui.Title("\n--- Remote Access Tools Installation Menu ---")
		m.checkStatuses(wu, components)

		for _, c := range components {
			status := tui.ColorRed + "[not installed]" + tui.ColorReset
			menuText := fmt.Sprintf("Install %s", c.Name)
			if c.IsInstalled {
				status = tui.ColorGreen + "[installed]" + tui.ColorReset
				if c.AllowReinstall {
					menuText = fmt.Sprintf("Reinstall %s", c.Name)
				}
			}
			fmt.Printf(" %s. %s %s\n", c.ID, menuText, status)
		}
		fmt.Println("\n 0. Back to Main Menu")
		fmt.Print("Your choice: ")

		choiceStr, _ := reader.ReadString('\n')
		choiceStr = strings.TrimSpace(choiceStr)

		if choiceStr == "0" {
			return nil
		}

		var chosenComponent *remoteComponent
		for _, c := range components {
			if c.ID == choiceStr {
				chosenComponent = c
				break
			}
		}

		if chosenComponent != nil {
			if chosenComponent.IsInstalled && !chosenComponent.AllowReinstall {
				tui.Warn(fmt.Sprintf("\n%s is already installed. To reinstall, please remove it using standard Windows tools first.", chosenComponent.Name))
				fmt.Println("Press Enter to continue...")
				_, _ = reader.ReadString('\n')
				continue
			}

			err := chosenComponent.InstallFunc(am, wu)
			if err != nil {
				tui.Error(fmt.Sprintf("\n--- ERROR during %s installation/reinstallation ---\n%v\n---------------------------------------\n", chosenComponent.Name, err))
			} else {
				tui.Success(fmt.Sprintf("\n--- %s successfully installed/reinstalled. ---", chosenComponent.Name))
			}
			fmt.Println("\nPress Enter to return to the menu...")
			reader.ReadString('\n')

		} else {
			tui.Error("\nInvalid choice. Please try again.")
			time.Sleep(2 * time.Second)
		}
	}
}

func (m *Module) checkStatuses(wu core.WinUtils, components []*remoteComponent) {
	for _, c := range components {
		installed, err := wu.ServiceExists(c.ServiceName)
		if err != nil {
			tui.Warn(fmt.Sprintf("Could not check status of service %s: %v", c.ServiceName, err))
			c.IsInstalled = false
		} else {
			c.IsInstalled = installed
		}
	}
}

func (m *Module) installTeamViewer(am core.AssetManager, wu core.WinUtils) error {
	tui.Info("\n-> Starting TeamViewer installation...")
	cfg := am.Cfg().TeamViewerConfig

	tui.InfoF("Requesting page: %s", cfg.ShortURL)
	client := &http.Client{}
	req, err := http.NewRequest("GET", cfg.ShortURL, nil)
	if err != nil {
		return fmt.Errorf("failed to create HTTP request: %w", err)
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/91.0.4472.124 Safari/537.36")
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("failed to execute HTTP request: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("failed to read response body: %w", err)
	}

	re := regexp.MustCompile(`var configId\s*=\s*"([^"]+)"`)
	matches := re.FindStringSubmatch(string(body))
	if len(matches) < 2 {
		return fmt.Errorf("could not find configId on the page")
	}
	configID := matches[1]
	tui.InfoF("Found configId: %s", configID)

	type ApiRequestBody struct {
		ConfigID       string `json:"ConfigId"`
		Version        string `json:"Version"`
		IsCustomModule bool   `json:"IsCustomModule"`
		Subdomain      string `json:"Subdomain"`
		ConnectionID   string `json:"ConnectionId"`
	}
	reqBody := ApiRequestBody{
		ConfigID:       configID,
		Version:        "15",
		IsCustomModule: true,
		Subdomain:      "1",
		ConnectionID:   "",
	}
	jsonBody, _ := json.Marshal(reqBody)

	tui.InfoF("Requesting direct link from API: %s", cfg.ApiURL)
	apiReq, err := http.NewRequest("POST", cfg.ApiURL, bytes.NewBuffer(jsonBody))
	if err != nil {
		return fmt.Errorf("failed to create API request: %w", err)
	}
	apiReq.Header.Set("Content-Type", "application/json;charset=UTF-8")
	apiReq.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/91.0.4472.124 Safari/537.36")
	apiReq.Header.Set("Accept", "application/json, text/plain, */*")

	apiResp, err := client.Do(apiReq)
	if err != nil {
		return fmt.Errorf("error executing API request: %w", err)
	}
	defer apiResp.Body.Close()

	if apiResp.StatusCode != http.StatusOK {
		errorBody, _ := io.ReadAll(apiResp.Body)
		return fmt.Errorf("API returned an error: %s. Response body: %s", apiResp.Status, string(errorBody))
	}

	directURLBody, err := io.ReadAll(apiResp.Body)
	if err != nil {
		return fmt.Errorf("failed to read response from API: %w", err)
	}
	directURL := strings.Trim(string(directURLBody), `"`)
	tui.InfoF("Received direct download link")

	installerName := "TeamViewer_Setup.exe"
	installerPath := filepath.Join(am.Cfg().AssetsCachePath, installerName)

	if _, err := am.DownloadHTTPWithProgress(directURL, installerPath); err != nil {
		return fmt.Errorf("failed to download installer: %w", err)
	}

	tui.Info("Starting TeamViewer installer in silent mode...")
	_, err = wu.RunCommand(installerPath, "/S")
	return err
}

func (m *Module) installLiteManager(am core.AssetManager, wu core.WinUtils) error {
	tui.Info("\n-> Starting LiteManager installation...")
	msiPath, err := am.DownloadToCache("LiteManager_Installer")
	if err != nil {
		return fmt.Errorf("failed to download LiteManager installer: %w", err)
	}

	tui.Info("Starting LiteManager installation in silent mode...")
	_, err = wu.RunCommand("msiexec.exe", "/i", msiPath, "/quiet", "/norestart")
	return err
}

func (m *Module) installGetad(am core.AssetManager, wu core.WinUtils) error {
	const assetName = "Getad_Agent"
	const serviceName = "MH_Getad"
	const installSubDir = "getad"

	installDir := filepath.Join(am.Cfg().RootPath, installSubDir)

	tui.Title("\n--- Starting Getad Agent installation/reinstallation ---")

	tui.Info("-> Step 1: Searching for and removing previous versions...")

	oldExePath, err := wu.FindFileRecursive(am.Cfg().RootPath, "getad*.exe")
	if err == nil {
		tui.InfoF("Found previous installation: %s", oldExePath)
		oldInstallDir := filepath.Dir(oldExePath)

		serviceExists, _ := wu.ServiceExists(serviceName)
		if serviceExists {
			tui.Info("Stopping and removing the service...")
			_, _ = wu.RunCommand(oldExePath, "stop")
			time.Sleep(2 * time.Second)
			_, err := wu.RunCommand(oldExePath, "remove")
			if err != nil {
				_, _ = wu.RunCommand(oldExePath, "uninstall")
			}
		}

		userStartup, commonStartup, err := wu.GetStartupFolders()
		if err == nil {
			for _, startupDir := range []string{userStartup, commonStartup} {
				entries, _ := os.ReadDir(startupDir)
				for _, entry := range entries {
					if strings.HasSuffix(strings.ToLower(entry.Name()), ".lnk") {
						if strings.HasPrefix(strings.ToLower(entry.Name()), "getad") {
							shortcutPath := filepath.Join(startupDir, entry.Name())
							tui.InfoF("Removing startup shortcut: %s", shortcutPath)
							_ = wu.DeleteFile(shortcutPath)
						}
					}
				}
			}
		}

		taskName, _ := wu.FindScheduledTaskByPath(oldExePath)
		if taskName != "" {
			tui.InfoF("Removing scheduled task '%s'...", taskName)
			_ = wu.DeleteScheduledTaskByName(taskName)
		}

		if strings.EqualFold(oldInstallDir, am.Cfg().RootPath) {
			tui.Warn("Getad is installed in the root folder, cleanup is not performed.")
		} else {
			tui.InfoF("Cleaning directory: %s", oldInstallDir)
			_ = wu.CleanDirectory(oldInstallDir)
		}

	} else {
		tui.Info("No previous versions found, performing a clean installation.")
	}
	_ = wu.CleanDirectory(installDir)
	_ = os.MkdirAll(installDir, 0755)

	tui.Info("\n-> Step 2: Installing the new version...")

	tui.InfoF("Adding path '%s' to Windows Defender exclusions...", installDir)
	if err := wu.AddDefenderExclusion(installDir); err != nil {
		tui.Warn(fmt.Sprintf("Failed to add exclusion: %v", err))
	}

	tui.Info("Downloading agent archive...")
	cachePath, err := am.DownloadToCache(assetName)
	if err != nil {
		return fmt.Errorf("failed to download agent archive: %w", err)
	}

	tui.InfoF("Unpacking archive to '%s'...", installDir)
	if err := am.UnpackToFlatDir(assetName, cachePath, installDir); err != nil {
		return fmt.Errorf("failed to unpack agent archive: %w", err)
	}

	serviceExe := filepath.Join(installDir, "getadsc.exe")
	if _, err := os.Stat(serviceExe); os.IsNotExist(err) {
		return fmt.Errorf("service executable not found: %s", serviceExe)
	}

	tui.Info("Installing the service...")
	if _, err := wu.RunCommand(serviceExe, "--startup", "auto", "install"); err != nil {
		return fmt.Errorf("failed to install the service: %w", err)
	}

	tui.Info("Starting the service...")
	if _, err := wu.RunCommand(serviceExe, "start"); err != nil {
		return fmt.Errorf("failed to start the service: %w", err)
	}

	tui.Info("Configuring service triggers...")
	triggers := []string{"start/machinepolicy", "start/userpolicy"}
	if err := wu.SetServiceTriggers(serviceName, triggers); err != nil {
		tui.Warn(fmt.Sprintf("Failed to set triggers: %v", err))
	}

	tui.Info("\n-> Step 3: Verifying service status...")
	time.Sleep(3 * time.Second)
	status, err := wu.GetServiceStatus(serviceName)
	if err != nil {
		return fmt.Errorf("failed to check service status: %w", err)
	}

	if status == "RUNNING" {
		tui.SuccessF("Service '%s' successfully installed and started.", serviceName)
	} else {
		return fmt.Errorf("service '%s' is installed, but its status is '%s', not 'RUNNING'", serviceName, status)
	}

	return nil
}
