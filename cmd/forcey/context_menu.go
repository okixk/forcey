package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

const (
	shcneAssocChanged = 0x08000000
	shcnfIDList       = 0x0000
)

var procSHChangeNotify = shell32.NewProc("SHChangeNotify")

var contextMenuInstallKeys = []string{
	`HKCU\Software\Classes\AllFilesystemObjects\shell\forcey`,
}

var contextMenuCleanupKeys = []string{
	`HKCU\Software\Classes\AllFilesystemObjects\shell\forcey`,
	`HKCU\Software\Classes\*\shell\forcey`,
	`HKCU\Software\Classes\Directory\shell\forcey`,
}

func runContextMenu(args []string) int {
	if len(args) != 1 {
		printContextMenuHelp()
		return 2
	}

	switch strings.ToLower(args[0]) {
	case "install", "enable":
		if err := installContextMenu(); err != nil {
			fail(err.Error())
			return 1
		}
		info("Explorer context menu installed for the current user.")
		info("Right-click one or more files or folders and choose “Forcey”.")
		info("On Windows 11 it appears under “Show more options”.")
		return 0
	case "remove", "uninstall", "disable":
		if err := removeContextMenu(); err != nil {
			fail(err.Error())
			return 1
		}
		info("Explorer context menu removed.")
		return 0
	case "status":
		if contextMenuInstalled() {
			info("Explorer context menu is installed.")
			return 0
		}
		info("Explorer context menu is not installed.")
		return 1
	default:
		printContextMenuHelp()
		return 2
	}
}

func printContextMenuHelp() {
	fmt.Println(`Usage:
  forcey context-menu install
  forcey context-menu remove
  forcey context-menu status`)
}

func installContextMenu() error {
	guiPath, err := contextMenuGUIPath()
	if err != nil {
		return err
	}
	command := fmt.Sprintf("%s \"%%1\"", quoteWindowsCommandArg(guiPath))
	iconPath := contextMenuIconPath(guiPath)

	for _, legacyKey := range contextMenuCleanupKeys[1:] {
		_ = regDeleteKey(legacyKey)
	}

	for _, key := range contextMenuInstallKeys {
		if err := regAddString(key, "MUIVerb", "Forcey"); err != nil {
			return err
		}
		if err := regAddString(key, "Icon", iconPath); err != nil {
			return err
		}
		if err := regAddString(key, "Position", "Bottom"); err != nil {
			return err
		}
		if err := regAddString(key, "MultiSelectModel", "Player"); err != nil {
			return err
		}
		if err := regAddDefault(key+`\command`, command); err != nil {
			return err
		}
	}
	notifyShellAssociationsChanged()
	return nil
}

func removeContextMenu() error {
	reg := filepath.Join(os.Getenv("SystemRoot"), "System32", "reg.exe")
	var failures []string
	for _, key := range contextMenuCleanupKeys {
		output, err := exec.Command(reg, "delete", key, "/f").CombinedOutput()
		if err != nil {
			text := strings.ToLower(string(output))
			if !strings.Contains(text, "unable to find") && !strings.Contains(text, "cannot find") && !strings.Contains(text, "nicht gefunden") {
				failures = append(failures, strings.TrimSpace(string(output)))
			}
		}
	}
	notifyShellAssociationsChanged()
	if len(failures) > 0 {
		return errors.New(strings.Join(failures, "; "))
	}
	return nil
}

func contextMenuInstalled() bool {
	reg := filepath.Join(os.Getenv("SystemRoot"), "System32", "reg.exe")
	for _, key := range contextMenuInstallKeys {
		if exec.Command(reg, "query", key+`\command`, "/ve").Run() != nil {
			return false
		}
	}
	return true
}

func contextMenuGUIPath() (string, error) {
	if path, err := exec.LookPath("forcey-gui.exe"); err == nil {
		if absolute, absErr := filepath.Abs(path); absErr == nil {
			path = absolute
		}
		if exists, _ := pathExists(path); exists {
			return path, nil
		}
	}

	executable, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("cannot locate forcey.exe: %w", err)
	}
	path := filepath.Join(filepath.Dir(executable), "forcey-gui.exe")
	if exists, _ := pathExists(path); !exists {
		return "", fmt.Errorf("forcey-gui.exe was not found next to %s; install or extract the complete release package", executable)
	}
	return path, nil
}

func contextMenuIconPath(guiPath string) string {
	iconPath := filepath.Join(filepath.Dir(guiPath), "forcey.ico")
	if exists, _ := pathExists(iconPath); exists {
		return iconPath
	}
	return guiPath
}

func quoteWindowsCommandArg(value string) string {
	return `"` + strings.ReplaceAll(value, `"`, `\"`) + `"`
}

func regDeleteKey(key string) error {
	reg := filepath.Join(os.Getenv("SystemRoot"), "System32", "reg.exe")
	output, err := exec.Command(reg, "delete", key, "/f").CombinedOutput()
	if err == nil {
		return nil
	}
	text := strings.ToLower(string(output))
	if strings.Contains(text, "unable to find") || strings.Contains(text, "cannot find") || strings.Contains(text, "nicht gefunden") {
		return nil
	}
	return fmt.Errorf("could not remove legacy context-menu key %s: %s", key, strings.TrimSpace(string(output)))
}

func regAddString(key, name, value string) error {
	reg := filepath.Join(os.Getenv("SystemRoot"), "System32", "reg.exe")
	output, err := exec.Command(reg, "add", key, "/v", name, "/t", "REG_SZ", "/d", value, "/f").CombinedOutput()
	if err != nil {
		return fmt.Errorf("could not write context-menu registry value %s: %s", name, strings.TrimSpace(string(output)))
	}
	return nil
}

func regAddDefault(key, value string) error {
	reg := filepath.Join(os.Getenv("SystemRoot"), "System32", "reg.exe")
	output, err := exec.Command(reg, "add", key, "/ve", "/t", "REG_SZ", "/d", value, "/f").CombinedOutput()
	if err != nil {
		return fmt.Errorf("could not write context-menu command: %s", strings.TrimSpace(string(output)))
	}
	return nil
}

func notifyShellAssociationsChanged() {
	procSHChangeNotify.Call(shcneAssocChanged, shcnfIDList, 0, 0)
}
