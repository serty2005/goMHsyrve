package winutils

import (
	"context"
	"encoding/csv"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"
	"unsafe"

	"github.com/mholt/archives"
	"go.bug.st/serial/enumerator"
	"golang.org/x/sys/windows"
)

func IsAdmin() bool {
	_, err := os.Open("\\\\.\\PHYSICALDRIVE0")
	return err == nil
}

func RunCommand(name string, args ...string) (string, error) {
	cmd := exec.Command(name, args...)
	cmd.Env = append(os.Environ(), "LANG=en_US.UTF-8")
	output, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("error executing '%s %v': %v, output: %s", name, args, err, string(output))
	}
	return strings.TrimSpace(string(output)), nil
}

func RunCommandWithEnv(env map[string]string, name string, args ...string) (string, error) {
	cmd := exec.Command(name, args...)
	newEnv := os.Environ()
	for key, value := range env {
		newEnv = append(newEnv, fmt.Sprintf("%s=%s", key, value))
	}
	cmd.Env = newEnv

	output, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("error executing '%s %v' with custom env: %v, output: %s", name, args, err, string(output))
	}
	return strings.TrimSpace(string(output)), nil
}

func CreateScheduledTask(taskName, executablePath, workingDir string) error {
	fmt.Printf("Creating/updating task '%s' via XML...\n", taskName)
	xmlContent, err := generateTaskXML(taskName, executablePath, workingDir)
	if err != nil {
		return fmt.Errorf("failed to generate XML for task: %w", err)
	}

	tempFile, err := os.CreateTemp("", "task-*.xml")
	if err != nil {
		return fmt.Errorf("failed to create temporary XML file: %w", err)
	}
	defer os.Remove(tempFile.Name())

	if _, err := tempFile.Write([]byte(xmlContent)); err != nil {
		tempFile.Close()
		return fmt.Errorf("failed to write XML to temporary file: %w", err)
	}
	tempFile.Close()

	output, err := RunCommand("schtasks", "/Create", "/TN", taskName, "/XML", tempFile.Name(), "/F")
	if err != nil {
		return fmt.Errorf("failed to create task from XML: %w", err)
	}

	fmt.Printf("Task '%s' successfully created/updated. schtasks output: %s\n", taskName, output)
	return nil
}

func generateTaskXML(taskName, executablePath, workingDir string) (string, error) {
	currentUser, err := user.Current()
	if err != nil {
		return "", fmt.Errorf("failed to determine current user: %w", err)
	}
	userID := currentUser.Username

	absExecutablePath, err := filepath.Abs(executablePath)
	if err != nil {
		return "", err
	}
	absWorkingDir, err := filepath.Abs(workingDir)
	if err != nil {
		return "", err
	}

	xmlTemplate := `<?xml version="1.0" encoding="UTF-16"?>
<Task version="1.2" xmlns="http://schemas.microsoft.com/windows/2004/02/mit/task">
  <RegistrationInfo>
    <Date>%s</Date>
    <Author>%s</Author>
    <Description>Autostart for %s</Description>
  </RegistrationInfo>
  <Triggers>
    <LogonTrigger>
      <Enabled>true</Enabled>
      <UserId>%s</UserId>
    </LogonTrigger>
  </Triggers>
  <Principals>
    <Principal id="Author">
      <UserId>%s</UserId>
      <LogonType>InteractiveToken</LogonType>
      <RunLevel>HighestAvailable</RunLevel>
    </Principal>
  </Principals>
  <Settings>
    <MultipleInstancesPolicy>IgnoreNew</MultipleInstancesPolicy>
    <DisallowStartIfOnBatteries>false</DisallowStartIfOnBatteries>
    <StopIfGoingOnBatteries>false</StopIfGoingOnBatteries>
    <AllowHardTerminate>true</AllowHardTerminate>
    <StartWhenAvailable>true</StartWhenAvailable>
    <RunOnlyIfNetworkAvailable>false</RunOnlyIfNetworkAvailable>
    <ExecutionTimeLimit>PT0S</ExecutionTimeLimit>
    <Priority>7</Priority>
  </Settings>
  <Actions Context="Author">
    <Exec>
      <Command>"%s"</Command>
      <WorkingDirectory>%s</WorkingDirectory>
    </Exec>
  </Actions>
</Task>`

	currentTime := time.Now().Format(time.RFC3339)
	return fmt.Sprintf(xmlTemplate,
		currentTime, userID, taskName, userID, userID,
		absExecutablePath, absWorkingDir,
	), nil
}

func GetComPorts() ([]string, error) {
	out, err := RunCommand("wmic", "path", "Win32_SerialPort", "get", "DeviceID")
	if err != nil {
		return nil, fmt.Errorf("failed to get COM port list via WMIC: %w", err)
	}

	lines := strings.Split(string(out), "\n")
	ports := []string{}
	re := regexp.MustCompile(`(COM\d+)`)

	for _, line := range lines {
		line = strings.TrimSpace(line)
		if re.MatchString(line) {
			ports = append(ports, line)
		}
	}
	return ports, nil
}

func IsProcessRunning(processName string) (bool, error) {
	out, err := RunCommand("tasklist", "/NH", "/FO", "CSV")
	if err != nil {
		return false, fmt.Errorf("failed to execute tasklist: %w", err)
	}

	r := csv.NewReader(strings.NewReader(out))
	records, err := r.ReadAll()
	if err != nil {
		return false, fmt.Errorf("failed to parse CSV output from tasklist: %w", err)
	}

	for _, record := range records {
		if len(record) > 0 {
			imageName := record[0]
			if strings.HasPrefix(strings.ToLower(imageName), strings.ToLower(processName)) {
				return true, nil
			}
		}
	}
	return false, nil
}

func ManageService(action, serviceName string) error {
	_, err := RunCommand("sc.exe", action, serviceName)
	if err != nil {
		fmt.Printf("Warning during 'sc %s %s' execution: %v\n", action, serviceName, err)
		return nil
	}
	fmt.Printf("Command 'sc %s %s' executed.\n", action, serviceName)
	return nil
}

func AddDefenderExclusion(path string) error {
	powerShellCommand := fmt.Sprintf("Add-MpPreference -ExclusionPath '%s'", path)
	_, err := RunCommand("powershell", "-NoProfile", "-Command", powerShellCommand)
	if err != nil {
		fmt.Printf("Warning when adding Defender exclusion: %v\n", err)
		return nil
	}
	fmt.Printf("Path '%s' added to Defender exclusions (or was already there).\n", path)
	return nil
}

func Is64BitOS() bool {
	return runtime.GOARCH == "amd64"
}

func ServiceExists(serviceName string) (bool, error) {
	_, err := RunCommand("sc.exe", "query", serviceName)
	if err == nil {
		return true, nil
	}
	if strings.Contains(err.Error(), "does not exist") || strings.Contains(err.Error(), "1060") {
		return false, nil
	}
	return false, fmt.Errorf("failed to perform service check for '%s': %w", serviceName, err)
}

func SetServiceTriggers(serviceName string, triggers []string) error {
	args := []string{"triggerinfo", serviceName}
	args = append(args, triggers...)
	output, err := RunCommand("sc.exe", args...)
	if err != nil {
		return fmt.Errorf("failed to set triggers for service '%s': %s. Error: %w", serviceName, output, err)
	}
	fmt.Printf("Triggers for service '%s' successfully set.\n", serviceName)
	return nil
}

type scannerInfo struct {
	Port        string
	Caption     string
	PNPDeviceID string
}

func GetScanners() ([]scannerInfo, error) {
	ports, err := enumerator.GetDetailedPortsList()
	if err != nil {
		return nil, fmt.Errorf("failed to get port list via native library: %w", err)
	}
	if len(ports) == 0 {
		return []scannerInfo{}, nil
	}
	var scanners []scannerInfo
	for _, port := range ports {
		if port.IsUSB {
			caption := port.Product
			pnpDeviceID := fmt.Sprintf("USB\\VID_%s&PID_%s", port.VID, port.PID)
			scanners = append(scanners, scannerInfo{
				Port:        port.Name,
				Caption:     caption,
				PNPDeviceID: pnpDeviceID,
			})
		}
	}
	return scanners, nil
}

func GetFileVersion(path string) (string, error) {
	size, err := windows.GetFileVersionInfoSize(path, nil)
	if err != nil {
		return "", fmt.Errorf("GetFileVersionInfoSize failed for %s: %w", path, err)
	}
	if size == 0 {
		return "", fmt.Errorf("no version info found in %s", path)
	}

	buffer := make([]byte, size)
	err = windows.GetFileVersionInfo(path, 0, size, unsafe.Pointer(&buffer[0]))
	if err != nil {
		return "", fmt.Errorf("GetFileVersionInfo failed for %s: %w", path, err)
	}

	var fixedInfo *windows.VS_FIXEDFILEINFO
	var len uint32
	err = windows.VerQueryValue(unsafe.Pointer(&buffer[0]), "\\", unsafe.Pointer(&fixedInfo), &len)
	if err != nil {
		return "", fmt.Errorf("VerQueryValue failed: could not find fixed file info block: %w", err)
	}
	if fixedInfo == nil {
		return "", fmt.Errorf("VS_FIXEDFILEINFO structure not found")
	}

	if fixedInfo.Signature != 0xFEEF04BD {
		return "", fmt.Errorf("invalid fixed file info signature")
	}

	major := uint16(fixedInfo.FileVersionMS >> 16)
	minor := uint16(fixedInfo.FileVersionMS & 0xffff)
	patch := uint16(fixedInfo.FileVersionLS >> 16)
	build := uint16(fixedInfo.FileVersionLS & 0xffff)

	return fmt.Sprintf("%d.%d.%d.%d", major, minor, patch, build), nil
}

func ListArchiveContents(archivePath string) ([]string, error) {
	var filePaths []string
	fsys, err := archives.FileSystem(context.Background(), archivePath, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to open archive %s as a file system: %w", archivePath, err)
	}
	err = fs.WalkDir(fsys, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		filePaths = append(filePaths, path)
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("failed to read contents of archive %s: %w", archivePath, err)
	}
	return filePaths, nil
}

func FindFileRecursive(root, pattern string) (string, error) {
	var foundPath string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			matched, _ := filepath.Match(pattern, d.Name())
			if matched {
				foundPath = path
				return fs.ErrExist
			}
		}
		return nil
	})
	if err == fs.ErrExist {
		return foundPath, nil
	}
	if err != nil {
		return "", err
	}
	return "", fmt.Errorf("file matching pattern '%s' not found in '%s'", pattern, root)
}

func GetStartupFolders() (user, common string, err error) {
	userConfigDir, err := os.UserConfigDir()
	if err != nil {
		return "", "", err
	}
	user = filepath.Join(userConfigDir, "..", "Roaming", "Microsoft", "Windows", "Start Menu", "Programs", "Startup")
	common = os.ExpandEnv(`%ProgramData%\Microsoft\Windows\Start Menu\Programs\StartUp`)
	return user, common, nil
}

func DeleteFile(path string) error {
	return os.Remove(path)
}

func CleanDirectory(path string) error {
	dir, err := os.ReadDir(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	for _, d := range dir {
		err := os.RemoveAll(filepath.Join(path, d.Name()))
		if err != nil {
			return err
		}
	}
	return nil
}

func FindScheduledTaskByPath(exePath string) (string, error) {
	out, err := RunCommand("schtasks", "/Query", "/V", "/FO", "CSV")
	if err != nil {
		return "", err
	}
	r := csv.NewReader(strings.NewReader(out))
	records, err := r.ReadAll()
	if err != nil {
		return "", err
	}
	absExePath, _ := filepath.Abs(exePath)
	for _, record := range records {
		if len(record) > 8 {
			taskName := record[0]
			taskToRun := record[8]
			absTaskPath, _ := filepath.Abs(strings.Trim(taskToRun, `"`))
			if strings.EqualFold(absTaskPath, absExePath) {
				return taskName, nil
			}
		}
	}
	return "", nil
}

func DeleteScheduledTaskByName(taskName string) error {
	_, err := RunCommand("schtasks", "/Delete", "/TN", taskName, "/F")
	return err
}

func GetServiceStatus(serviceName string) (string, error) {
	out, err := RunCommand("sc.exe", "query", serviceName)
	if err != nil {
		if strings.Contains(err.Error(), "1060") {
			return "NOT_FOUND", nil
		}
		return "", err
	}

	re := regexp.MustCompile(`(STOPPED|START_PENDING|STOP_PENDING|RUNNING|CONTINUE_PENDING|PAUSE_PENDING|PAUSED)`)
	matches := re.FindStringSubmatch(out)

	if len(matches) > 1 {
		return matches[1], nil
	}

	return "UNKNOWN", fmt.Errorf("failed to determine service status from sc.exe output")
}

func CreateShortcut(shortcutPath, targetPath string) error {
	psScript := fmt.Sprintf(`
        $WshShell = New-Object -comObject WScript.Shell
        $Shortcut = $WshShell.CreateShortcut("%s")
        $Shortcut.TargetPath = "%s"
        $Shortcut.Save()
    `, shortcutPath, targetPath)

	cmd := exec.Command("powershell", "-NoProfile", "-Command", psScript)
	output, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("failed to create shortcut using PowerShell: %w, output: %s", err, string(output))
	}
	return nil
}
