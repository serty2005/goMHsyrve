package tui

import (
	"bufio"
	"fmt"
	"goMH/core"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
)

// Installer - локальный интерфейс, чтобы не импортировать main
type Installer core.Installer

func clearScreen() {
	if runtime.GOOS == "windows" {
		cmd := exec.Command("cmd", "/c", "cls")
		cmd.Stdout = os.Stdout
		_ = cmd.Run()
	} else {
		fmt.Print("\033[H\033[2J")
	}
}

func ShowMenu(modules []Installer) (Installer, error) {
	reader := bufio.NewReader(os.Stdin)

	for {
		clearScreen()
		fmt.Println(ColorYellow + "==================================================" + ColorReset)
		fmt.Println(ColorYellow + "    MYHORECA INSTALLER (golang) v0.1.0-syrve		 " + ColorReset)
		fmt.Println(ColorYellow + "==================================================" + ColorReset)
		fmt.Println()

		for i, mod := range modules {
			fmt.Printf(" %d. %s\n", i+1, mod.MenuText())
		}
		fmt.Println()
		fmt.Println(" Q. Exit")
		fmt.Println()
		fmt.Print("Enter the item number and press Enter: ")

		choiceStr, _ := reader.ReadString('\n')
		choiceStr = strings.TrimSpace(choiceStr)

		if strings.EqualFold(choiceStr, "q") {
			return nil, fmt.Errorf("user chose to exit")
		}

		choiceInt, err := strconv.Atoi(choiceStr)
		if err != nil || choiceInt < 1 || choiceInt > len(modules) {
			Error("\nInvalid choice. Press Enter to try again.")
			_, _ = reader.ReadString('\n') // Ожидаем нажатия Enter
			continue
		}

		return modules[choiceInt-1], nil
	}
}
