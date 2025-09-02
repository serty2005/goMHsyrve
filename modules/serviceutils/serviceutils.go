package serviceutils

import (
	"archive/zip"
	"bufio"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"goMH/config"
	"goMH/core"

	// "goMH/modules/syrve" // Закомментировано, так как патчи отключены
	"goMH/tui"
	"io"
	"io/fs"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/mholt/archives"
)

// fileToArchive хранит путь к файлу на диске и желаемый путь внутри архива.
type fileToArchive struct {
	SourcePath       string
	OriginalPath     string
	OriginalBaseName string
}

type Module struct{}

func (m *Module) ID() string {
	return "ServiceUtils"
}

func (m *Module) MenuText() string {
	return "Maintenance Utilities"
}

// Run управляет подменю утилит
func (m *Module) Run(am core.AssetManager, wu core.WinUtils) error {
	reader := bufio.NewReader(os.Stdin)

	for {
		tui.Title("\n--- Maintenance Utilities Menu ---")
		fmt.Println(" 1. Clean temporary files")
		fmt.Println(" 2. Log Collector")
		fmt.Println(" 3. Real-time log viewer (tail -f)")
		// fmt.Println(" 4. Syrve Front Patches") // Функционал временно отключен
		fmt.Println("\n 0. Back to Main Menu")
		fmt.Print("Your choice: ")

		choiceStr, _ := reader.ReadString('\n')
		choiceStr = strings.TrimSpace(choiceStr)

		var err error
		switch choiceStr {
		case "1":
			err = m.cleanTempFiles(am)
		case "2":
			err = m.collectLogs(am)
		case "3":
			err = m.viewLog(am)
		/*
			case "4":
				err = m.updateSyrvePatches(am, wu)
		*/
		case "0":
			tui.Info("Returning to main menu.")
			return nil
		default:
			tui.Error("Invalid choice. Please try again.")
			time.Sleep(2 * time.Second)
			continue
		}

		if err != nil {
			tui.Error(fmt.Sprintf("\n--- OPERATION FINISHED WITH AN ERROR ---\n%v\n---------------------------------------\n", err))
		} else {
			tui.Success("\n--- Operation completed successfully. ---")
		}

		fmt.Println("\nPress Enter to return to the utilities menu...")
		reader.ReadString('\n')
	}
}

// --- Пункт 1: Очистка временных файлов ---
func (m *Module) cleanTempFiles(am core.AssetManager) error {
	pathsToCleanRaw := am.Cfg().MaintenanceConfig.TempPaths
	if len(pathsToCleanRaw) == 0 {
		return errors.New("the 'temp_paths' list in the configuration is empty")
	}

	tui.Info("Starting analysis and cleanup of temporary files...")
	var totalFreed int64

	var finalPathsToProcess []string
	for _, rawPath := range pathsToCleanRaw {
		expandedPath := os.ExpandEnv(rawPath)
		if strings.Contains(expandedPath, "*") {
			matches, err := filepath.Glob(expandedPath)
			if err == nil {
				finalPathsToProcess = append(finalPathsToProcess, matches...)
			} else {
				tui.Warn(fmt.Sprintf("Error while searching by pattern '%s': %v", expandedPath, err))
			}
		} else {
			finalPathsToProcess = append(finalPathsToProcess, expandedPath)
		}
	}

	for _, path := range finalPathsToProcess {
		tui.InfoF("Processing: %s", path)

		fi, err := os.Stat(path)
		if os.IsNotExist(err) {
			tui.Info("  Path does not exist. Skipping.")
			continue
		}
		if err != nil {
			tui.Warn(fmt.Sprintf("  Could not get path info: %v. Skipping.", err))
			continue
		}

		if !fi.IsDir() {
			size := fi.Size()
			if err := os.Remove(path); err != nil {
				tui.Warn(fmt.Sprintf("  Failed to delete file %s: %v", path, err))
			} else {
				totalFreed += size
			}
			continue
		}

		dirEntries, err := os.ReadDir(path)
		if err != nil {
			tui.Warn(fmt.Sprintf("  Failed to read directory %s: %v. Skipping.", path, err))
			continue
		}

		if len(dirEntries) == 0 {
			tui.Info("  Directory is empty.")
			continue
		}

		var currentPathSize int64
		for _, entry := range dirEntries {
			fullPath := filepath.Join(path, entry.Name())
			size, err := getPathSize(fullPath)
			if err != nil {
				tui.Warn(fmt.Sprintf("  Failed to calculate size of %s: %v", entry.Name(), err))
				continue
			}
			currentPathSize += size
		}

		tui.InfoF("  Found to delete: %.2f MB. Starting deletion...", float64(currentPathSize)/1024/1024)
		for _, entry := range dirEntries {
			fullPath := filepath.Join(path, entry.Name())
			if err := os.RemoveAll(fullPath); err != nil {
				tui.Warn(fmt.Sprintf("  Failed to delete %s: %v", fullPath, err))
			}
		}
		totalFreed += currentPathSize
	}

	tui.SuccessF("\nCleanup complete. Total space freed: %.2f MB", float64(totalFreed)/1024/1024)
	return nil
}

func getPathSize(path string) (int64, error) {
	var size int64
	err := filepath.Walk(path, func(_ string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if !info.IsDir() {
			size += info.Size()
		}
		return err
	})
	return size, err
}

// --- Пункт 2: Сборщик логов ---
func (m *Module) collectLogs(am core.AssetManager) error {
	reader := bufio.NewReader(os.Stdin)

	fmt.Print("For how many days do you need to collect logs? (e.g., 7): ")
	daysStr, _ := reader.ReadString('\n')
	days, err := strconv.Atoi(strings.TrimSpace(daysStr))
	if err != nil || days <= 0 {
		return errors.New("invalid number of days, must be a positive number")
	}

	availableDirs := m.findLogDirectories(am.Cfg())
	if len(availableDirs) == 0 {
		return errors.New("no available log directories found based on the configuration")
	}

	tui.Title("\n--- Available directories for log collection ---")
	for i, dir := range availableDirs {
		fmt.Printf(" %d. %s\n", i+1, dir)
	}
	fmt.Print("Specify the numbers of the paths to collect logs from (comma-separated, e.g., 1,3): ")
	choiceStr, _ := reader.ReadString('\n')
	choiceStr = strings.TrimSpace(choiceStr)

	var selectedDirs []string
	parts := strings.Split(choiceStr, ",")
	for _, part := range parts {
		idx, err := strconv.Atoi(strings.TrimSpace(part))
		if err != nil || idx < 1 || idx > len(availableDirs) {
			tui.Warn(fmt.Sprintf("Invalid number '%s', skipping.", part))
			continue
		}
		selectedDirs = append(selectedDirs, availableDirs[idx-1])
	}

	if len(selectedDirs) == 0 {
		return errors.New("no valid directories selected for log collection")
	}

	cutoffDate := time.Now().AddDate(0, 0, -days)
	tui.InfoF("Searching for files (.log, .txt, .zip, .gz) modified after %s", cutoffDate.Format("2006-01-02"))

	var filesToArchive []fileToArchive
	tempExtractDir, err := os.MkdirTemp("", "log_collector_extract_*")
	if err != nil {
		return fmt.Errorf("failed to create temporary directory: %w", err)
	}
	defer os.RemoveAll(tempExtractDir)

	for _, dir := range selectedDirs {
		tui.InfoF("Scanning: %s", dir)
		filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return nil
			}
			info, err := d.Info()
			if err != nil {
				return nil
			}
			if !info.ModTime().After(cutoffDate) {
				return nil
			}

			lowerName := strings.ToLower(d.Name())
			if strings.HasSuffix(lowerName, ".log") || strings.HasSuffix(lowerName, ".txt") {
				filesToArchive = append(filesToArchive, fileToArchive{
					SourcePath:       path,
					OriginalPath:     path,
					OriginalBaseName: d.Name(),
				})
			} else if strings.HasSuffix(lowerName, ".zip") || strings.HasSuffix(lowerName, ".gz") || strings.HasSuffix(lowerName, ".7z") {
				tui.InfoF("  Found archive, processing: %s", d.Name())
				extractedLogs, err := m.handleArchive(path, tempExtractDir)
				if err != nil {
					tui.Warn(fmt.Sprintf("    Failed to process archive %s: %v", d.Name(), err))
				} else {
					filesToArchive = append(filesToArchive, extractedLogs...)
				}
			}
			return nil
		})
	}

	if len(filesToArchive) == 0 {
		return errors.New("no suitable log files found for the specified period in the selected folders")
	}

	return m.createLogArchive(filesToArchive, am.Cfg().RootPath, days)
}

func (m *Module) handleArchive(archivePath, tempDir string) ([]fileToArchive, error) {
	extractedGzip, err := m.extractLogFromGzip(archivePath, tempDir)
	if err == nil {
		return []fileToArchive{extractedGzip}, nil
	}

	tui.InfoF("    ...not a GZIP, trying as a standard archive (ZIP, 7z...)")
	extractedUniversal, errUniversal := m.extractLogsFromUniversalArchive(archivePath, tempDir)
	if errUniversal == nil {
		return extractedUniversal, nil
	}

	return nil, err
}

func (m *Module) extractLogFromGzip(gzipPath, tempDir string) (fileToArchive, error) {
	gzipFile, err := os.Open(gzipPath)
	if err != nil {
		return fileToArchive{}, err
	}
	defer gzipFile.Close()

	gzipReader, err := gzip.NewReader(gzipFile)
	if err != nil {
		return fileToArchive{}, err
	}
	defer gzipReader.Close()

	baseName := gzipReader.Name
	if baseName == "" {
		baseName = strings.TrimSuffix(filepath.Base(gzipPath), filepath.Ext(gzipPath))
	}
	destPath := filepath.Join(tempDir, baseName)

	destFile, err := os.Create(destPath)
	if err != nil {
		return fileToArchive{}, err
	}
	defer destFile.Close()

	if _, err := io.Copy(destFile, gzipReader); err != nil {
		return fileToArchive{}, err
	}

	return fileToArchive{
		SourcePath:       destPath,
		OriginalPath:     gzipPath,
		OriginalBaseName: baseName,
	}, nil
}

func (m *Module) extractLogsFromUniversalArchive(archivePath, tempDir string) ([]fileToArchive, error) {
	fsys, err := archives.FileSystem(context.Background(), archivePath, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to open as filesystem: %w", err)
	}

	var extractedLogs []fileToArchive
	err = fs.WalkDir(fsys, ".", func(pathInArchive string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		lowerName := strings.ToLower(pathInArchive)
		if !(strings.HasSuffix(lowerName, ".log") || strings.HasSuffix(lowerName, ".txt")) {
			return nil
		}
		srcFile, err := fsys.Open(pathInArchive)
		if err != nil {
			return nil
		}
		defer srcFile.Close()

		uniqueDestName := fmt.Sprintf("%s_%s",
			strings.TrimSuffix(filepath.Base(archivePath), filepath.Ext(archivePath)),
			strings.ReplaceAll(pathInArchive, "/", "_"))
		destPath := filepath.Join(tempDir, uniqueDestName)

		destFile, err := os.Create(destPath)
		if err != nil {
			return nil
		}
		defer destFile.Close()

		if _, err := io.Copy(destFile, srcFile); err != nil {
			return nil
		}

		extractedLogs = append(extractedLogs, fileToArchive{
			SourcePath:       destPath,
			OriginalPath:     archivePath,
			OriginalBaseName: d.Name(),
		})
		return nil
	})
	return extractedLogs, err
}

func (m *Module) findLogDirectories(cfg *config.Config) []string {
	dirMap := make(map[string]bool)

	potentialPaths := []string{}
	potentialPaths = append(potentialPaths, cfg.MaintenanceConfig.LogCollectorPaths...)
	potentialPaths = append(potentialPaths, filepath.Join(os.ExpandEnv(cfg.RootPath), "logs"))

	for _, path := range potentialPaths {
		expandedPath := os.ExpandEnv(path)
		if strings.Contains(expandedPath, "*") {
			matches, err := filepath.Glob(expandedPath)
			if err == nil {
				for _, match := range matches {
					if fi, err := os.Stat(match); err == nil && fi.IsDir() {
						dirMap[match] = true
					}
				}
			}
		} else {
			if _, err := os.Stat(expandedPath); err == nil {
				dirMap[expandedPath] = true
			}
		}
	}

	var result []string
	for dir := range dirMap {
		result = append(result, dir)
	}
	return result
}

func (m *Module) createLogArchive(files []fileToArchive, rootPath string, days int) error {
	archiveDir := filepath.Join(rootPath, "log_collector")
	if err := os.MkdirAll(archiveDir, 0755); err != nil {
		return fmt.Errorf("failed to create directory for archives %s: %w", archiveDir, err)
	}

	datetimeStr := time.Now().Format("2006-01-02_1504")
	archiveName := fmt.Sprintf("logs_%s_%ddelta.zip", datetimeStr, days)
	archivePath := filepath.Join(archiveDir, archiveName)

	tui.InfoF("Creating archive: %s", archivePath)
	archiveFile, err := os.Create(archivePath)
	if err != nil {
		return fmt.Errorf("failed to create archive file: %w", err)
	}
	defer archiveFile.Close()

	zipWriter := zip.NewWriter(archiveFile)
	defer zipWriter.Close()

	re := regexp.MustCompile(`[\\/:]`)

	for _, file := range files {
		tui.InfoF("  Adding: %s", file.OriginalPath)

		f, err := os.Open(file.SourcePath)
		if err != nil {
			tui.Warn(fmt.Sprintf("    Failed to open file: %v", err))
			continue
		}
		defer f.Close()

		dir := filepath.Dir(file.OriginalPath)
		sanitizedDir := re.ReplaceAllString(dir, "_")
		sanitizedDir = strings.TrimPrefix(sanitizedDir, "_")

		baseName := file.OriginalBaseName
		internalPath := filepath.Join(sanitizedDir, baseName)

		w, err := zipWriter.Create(internalPath)
		if err != nil {
			tui.Warn(fmt.Sprintf("    Failed to create entry in archive: %v", err))
			continue
		}
		if _, err := io.Copy(w, f); err != nil {
			tui.Warn(fmt.Sprintf("    Failed to copy data to archive: %v", err))
		}
	}
	tui.SuccessF("%d files added to the archive.", len(files))
	return nil
}

// --- Пункт 3: Просмотр лога в реальном времени ---
func (m *Module) viewLog(am core.AssetManager) error {
	allLogDirs := m.findLogDirectories(am.Cfg())
	if len(allLogDirs) == 0 {
		return errors.New("no log directories found")
	}

	today := time.Now()
	year, month, day := today.Date()
	startOfDay := time.Date(year, month, day, 0, 0, 0, 0, today.Location())

	dirsWithTodayLogs := make(map[string][]string)
	var dirList []string

	for _, dir := range allLogDirs {
		var todayFiles []string
		filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return nil
			}
			lowerName := strings.ToLower(d.Name())
			if !(strings.HasSuffix(lowerName, ".log") || strings.HasSuffix(lowerName, ".txt")) {
				return nil
			}
			info, err := d.Info()
			if err != nil {
				return nil
			}
			if info.ModTime().After(startOfDay) {
				todayFiles = append(todayFiles, path)
			}
			return nil
		})

		if len(todayFiles) > 0 {
			sort.Strings(todayFiles)
			dirsWithTodayLogs[dir] = todayFiles
			dirList = append(dirList, dir)
		}
	}

	if len(dirList) == 0 {
		return errors.New("no log files found for today")
	}
	sort.Strings(dirList)

	reader := bufio.NewReader(os.Stdin)
	tui.Title("\n--- Found today's logs in the following folders: ---")
	for i, dir := range dirList {
		fmt.Printf(" %d. %s (%d files)\n", i+1, dir, len(dirsWithTodayLogs[dir]))
	}
	fmt.Print("Select folder number: ")
	choiceStr, _ := reader.ReadString('\n')
	choice, err := strconv.Atoi(strings.TrimSpace(choiceStr))
	if err != nil || choice < 1 || choice > len(dirList) {
		return errors.New("invalid folder choice")
	}
	selectedDirKey := dirList[choice-1]
	filesInSelectedDir := dirsWithTodayLogs[selectedDirKey]

	tui.Title(fmt.Sprintf("\n--- Recent logs in: %s ---", selectedDirKey))
	for i, file := range filesInSelectedDir {
		fmt.Printf(" %d. %s\n", i+1, filepath.Base(file))
	}
	fmt.Print("Select file number to view: ")
	choiceStr, _ = reader.ReadString('\n')
	choice, err = strconv.Atoi(strings.TrimSpace(choiceStr))
	if err != nil || choice < 1 || choice > len(filesInSelectedDir) {
		return errors.New("invalid file choice")
	}
	selectedLog := filesInSelectedDir[choice-1]

	return m.tailFile(selectedLog, 50)
}

func (m *Module) tailFile(filePath string, lineCount int) error {
	tui.Title(fmt.Sprintf("\n--- Viewing file: %s ---", filePath))
	tui.Info("--- Controls: [Ctrl+C] - exit | [Ctrl+S] - pause | [Ctrl+Q] - resume ---")
	time.Sleep(1 * time.Second)

	file, err := os.Open(filePath)
	if err != nil {
		return err
	}
	defer file.Close()

	startPos, err := findStartOfLastNLines(file, lineCount)
	if err != nil {
		return fmt.Errorf("could not determine start position: %w", err)
	}
	if _, err := file.Seek(startPos, io.SeekStart); err != nil {
		return fmt.Errorf("could not seek in file: %w", err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	if _, err := io.Copy(os.Stdout, file); err != nil {
		return err
	}

	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			fmt.Println("\n--- Viewing finished. ---")
			return nil
		case <-ticker.C:
			if _, err := io.Copy(os.Stdout, file); err != nil {
				tui.Warn(fmt.Sprintf("\nError reading file (it may have been deleted): %v", err))
				return nil
			}
		}
	}
}

func findStartOfLastNLines(file *os.File, n int) (int64, error) {
	stat, err := file.Stat()
	if err != nil {
		return 0, err
	}
	fileSize := stat.Size()
	if fileSize == 0 {
		return 0, nil
	}

	const bufferSize = 4096
	buffer := make([]byte, bufferSize)
	lineCount := 0
	var readPos int64 = fileSize

	for {
		var readSize int64 = bufferSize
		if readPos < bufferSize {
			readSize = readPos
		}
		readPos -= readSize

		_, err := file.Seek(readPos, io.SeekStart)
		if err != nil {
			return 0, err
		}

		bytesRead, err := file.Read(buffer[:readSize])
		if err != nil {
			return 0, err
		}

		for i := bytesRead - 1; i >= 0; i-- {
			if buffer[i] == '\n' {
				lineCount++
				if lineCount >= n {
					return readPos + int64(i) + 1, nil
				}
			}
		}

		if readPos == 0 {
			break
		}
	}

	return 0, nil
}

// --- Пункт 4: Обновление патчей SyrveFront (закомментировано) ---
/*
func (m *Module) updateSyrvePatches(am core.AssetManager, wu core.WinUtils) error {
	const syrveFrontDir = `C:\Program Files\Syrve\syrveRMS\Front.Net`
	const syrveFrontExe = `Syrve.Front.Net.exe` // Hypothetical name

	frontExePath := filepath.Join(syrveFrontDir, syrveFrontExe)

	if _, err := os.Stat(frontExePath); os.IsNotExist(err) {
		return fmt.Errorf("Syrve Front installation not found at standard path: %s", syrveFrontDir)
	}

	tui.Info("Determining installed Syrve Front version...")
	fullVersion, err := wu.GetFileVersion(frontExePath)
	if err != nil {
		return fmt.Errorf("failed to determine file version for %s: %w", syrveFrontExe, err)
	}
	tui.SuccessF("Found version: %s", fullVersion)

	parts := strings.Split(fullVersion, ".")
	if len(parts) < 3 {
		return fmt.Errorf("invalid version format: %s", fullVersion)
	}

	shortVersion := parts[0] + parts[1] + parts[2][0:1]

	backupDir := filepath.Join(am.Cfg().RootPath, shortVersion)

	return syrve.RunPatchWorkflow(am, wu, shortVersion, syrveFrontDir, backupDir)
}
*/
