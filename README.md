# Syrve Installer Utility

A command-line utility designed for technical support specialists to simplify the installation and maintenance of Syrve software on Windows systems.

## Key Features

-   **Syrve Installation:**
    -   Install Syrve BackOffice (RMS & Chain/HQ), Syrve Front, and Syrve Loyalty (Card).
    -   Smart version selection using a remote `manifest.json` file, eliminating the need to manually enter version numbers.
    -   Checks for the availability of Front installers on the distribution server.

-   **Flexible Installation Modes:**
    -   **Standard Install:** Performs a standard system-wide installation. The menu intelligently filters out versions older than the one already installed to prevent accidental downgrades.
    -   **Portable Install:** Downloads and unpacks a pre-configured version into a separate directory (`C:\MH\SyrvePortable`), creating a desktop shortcut. This is ideal for testing or running multiple versions.

-   **Remote Access Tools:**
    -   A dedicated submenu for installing essential remote support software:
        -   TeamViewer (with custom module integration)
        -   LiteManager
        -   Getad Agent (with auto-cleanup of old versions)

-   **Maintenance Utilities:**
    -   A suite of tools to help with system diagnostics and cleanup:
        -   **Log Collector:** Gathers recent log files from various Syrve/iiko directories into a single zip archive.
        -   **Temp File Cleaner:** Cleans temporary files from common Windows and user directories to free up disk space.
        -   **Real-time Log Viewer:** A `tail -f` like utility to monitor log files in real time directly from the console.

## Prerequisites

1.  **Operating System:** Windows only.
2.  **Administrator Rights:** The utility **must** be run as an Administrator to perform installations and manage system services.

## How to Use

1.  Download the latest release (`goMH_x64.exe` or `goMH_x86.exe`) from the [Releases page](https://github.com/serty2005/goMHsyrve/releases).
2.  Right-click the `.exe` file and select "Run as administrator".
3.  Follow the on-screen menu prompts.

The utility is configured via a `config.json` file. If a `config.json` is not found next to the executable, the utility will attempt to download it from a predefined remote URL.

## Building from Source

1.  Ensure you have Go (version 1.23 or newer) installed.
2.  Clone the repository.
3.  Navigate to the project directory and run the build command:
    ```bash
    # For 64-bit
    go build -o goMH_x64.exe

    # For 32-bit
    GOARCH=386 go build -o goMH_x86.exe
    ```