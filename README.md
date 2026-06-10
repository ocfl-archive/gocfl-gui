# gocfl-gui

`gocfl-gui` is a graphical user interface for [gocfl](https://github.com/ocfl-archive/gocfl), a tool for managing [Oxford Common File Layout (OCFL)](https://ocfl.io/) repositories.

The application is based on the [Fyne](https://fyne.io/) toolkit and provides an intuitive interface for interacting with OCFL objects and storage structures.

> **Note:** This is a prototype. Currently, only **validation** is implemented and functional. Other features are planned for future releases.

## Features

- **Storage Root Management**: Selection and management of OCFL storage roots.
- **Object Interaction**: Browsing and selecting OCFL objects.
- **Validation**: Integrated functions for validating OCFL objects.
- **Virtual File System (VFS)**: Support for various file system backends via OCFL-VFS.
- **Embedded Terminal**: Direct display of logs and process outputs within the GUI.

## Prerequisites

- Go (Version 1.26 or newer)
- Dependencies for Fyne (see [Fyne Setup Guide](https://developer.fyne.io/started/))

## Installation

Clone the repository and build the application:

```bash
git clone https://github.com/ocfl-archive/gocfl-gui.git
cd gocfl-gui
go build ./cmd/gocfl-gui
```

## Usage

Start the application:

```bash
./gocfl-gui
```

In the interface, you can:
1. Select the **Storage Root** path.
2. Select the desired **Object**.
3. Perform actions like **Validate Object** to check integrity.

## License

This project is licensed under the Apache License Version 2.0. See [LICENSE](LICENSE) for details.