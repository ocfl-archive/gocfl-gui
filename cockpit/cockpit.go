package cockpit

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
	"github.com/fyne-io/terminal"
	"github.com/ocfl-archive/gocfl-gui/pkg/openfile"
	"github.com/ocfl-archive/gocfl-gui/validate"
	"github.com/ocfl-archive/gocfl/v3/pkg/ocfllogger"
)

// Cockpit represents the main GUI structure for gocfl-gui
type Cockpit struct {
	Window           fyne.Window
	LogWidget        *terminal.Terminal
	pipeWriter       io.WriteCloser
	logWriter        io.Writer
	logActive        bool
	logReady         chan struct{}
	logOnce          bool
	AllFS            map[string]fs.FS
	Logger           ocfllogger.OCFLLogger
	Vfs              fs.FS
	storageRootEntry *widget.Entry
	objectEntry      *widget.Entry
}

type cockpitWriter struct {
	c *Cockpit
}

type nopWriteCloser struct {
	io.Writer
}

func (nopWriteCloser) Close() error { return nil }

func (w *cockpitWriter) Write(p []byte) (n int, err error) {
	// Wir speichern die ursprüngliche Länge für den Rückgabewert
	origLen := len(p)

	// Ersetze \n durch \r\n, aber vermeide doppelte \r\n
	// Zuerst normalisieren wir auf \n
	data := bytes.ReplaceAll(p, []byte("\r\n"), []byte("\n"))
	// Dann machen wir daraus \r\n
	data = bytes.ReplaceAll(data, []byte("\n"), []byte("\r\n"))

	if w.c.IsConsoleReady() {
		_, err = w.c.pipeWriter.Write(data)
	}
	// Auch für Stdout nutzen wir die modifizierten Daten
	_, _ = os.Stdout.Write(data)

	// io.Writer contract: n muss <= len(p) sein.
	// Da wir die Daten erweitert haben, geben wir einfach die ursprüngliche Länge zurück,
	// um die Caller (wie bytes.Buffer) nicht zu verwirren.
	return origLen, err
}

// NewCockpit initializes and returns a new Cockpit instance
func NewCockpit(app fyne.App) *Cockpit {
	w := app.NewWindow("gocfl Cockpit")

	c := &Cockpit{
		Window:   w,
		logReady: make(chan struct{}),
	}

	// 1. Virtuelle Datenkanäle erstellen (Täuscht dem Terminal Eingabe/Ausgabe vor)
	reader, writer := io.Pipe()
	// terminalIn wird nicht aktiv genutzt. Es muss ein io.WriteCloser sein, da das Terminal
	// Eingaben (Tastatur) dorthin schreibt. Wir verwerfen diese einfach.
	terminalIn := nopWriteCloser{io.Discard}

	c.pipeWriter = writer
	c.logWriter = &cockpitWriter{c: c}

	// 2. Terminal-Widget erzeugen
	term := terminal.New()
	c.LogWidget = term

	go func() {
		// RunWithConnection blockiert, solange Daten fliessen.
		_ = term.RunWithConnection(terminalIn, reader)
		// Wir setzen logActive nicht auf false, da Show() es wieder aktivieren könnte
		// oder wir lassen es so, falls das Terminal wirklich beendet wird.
		c.logActive = false
	}()

	// Initialisierung signalisieren
	close(c.logReady)

	// Create input fields for storage root and object
	c.storageRootEntry = widget.NewEntry()
	c.storageRootEntry.SetPlaceHolder("Storage Root Path")
	c.objectEntry = widget.NewEntry()
	c.objectEntry.SetPlaceHolder("Object Path")

	storageRootBtn := widget.NewButton("Storage Root", func() {
		openfile.ShowOpenFileDialog(c.AllFS, "", func(fsys fs.FS, path string, fsKey string) {
			if fsys == nil {
				return
			}
			c.storageRootEntry.SetText(fmt.Sprintf("vfs:/%s/%s", fsKey, path))
		}, c.Window)
	})

	objectBtn := widget.NewButton("Object", func() {
		openfile.ShowOpenFileDialog(c.AllFS, "", func(fsys fs.FS, path string, fsKey string) {
			if fsys == nil {
				return
			}
			c.objectEntry.SetText(fmt.Sprintf("vfs:/%s/%s", fsKey, path))
		}, c.Window)
	})

	exitBtn := widget.NewButtonWithIcon("Exit", theme.LogoutIcon(), func() {
		app.Quit()
	})

	// Create the two-line layout for storage root and object
	// Left side: Buttons (aligned to same width), Middle: Entry fields, Right: Exit button (spans 2 rows)
	buttonCol := container.NewGridWithColumns(1, storageRootBtn, objectBtn)
	entryCol := container.NewGridWithColumns(1, c.storageRootEntry, c.objectEntry)

	// Combine buttons and entries so entries take the remaining space
	inputLayout := container.NewBorder(nil, nil, buttonCol, nil, entryCol)

	// topLayout only contains the input fields now
	topLayout := container.NewBorder(nil, nil, nil, nil, inputLayout)

	// Create action buttons
	createBtn := widget.NewButtonWithIcon("Create", theme.DocumentCreateIcon(), func() {
		c.Log("\033[32m[INFO]\033[0m Action: Create")
	})
	createBtn.Disable()

	extractBtn := widget.NewButtonWithIcon("Extract", theme.DownloadIcon(), func() {
		c.Log("\033[31m[ERROR]\033[0m Action: Extract")
	})
	extractBtn.Disable()

	metadataBtn := widget.NewButtonWithIcon("Metadata", theme.InfoIcon(), func() {
		c.Log("\033[33m[WARN]\033[0m Action: Metadata")
	})
	metadataBtn.Disable()

	newObjectBtn := widget.NewButtonWithIcon("New Object", theme.ContentAddIcon(), func() {
		openfile.ShowSaveFileDialog("Create New Object", false, c.AllFS, func(fsys fs.FS, path string, fsKey string) {
			if fsys == nil {
				c.Log("Error: No filesystem selected")
				return
			}
			c.Log(fmt.Sprintf("New object path: vfs:/%s/%s", fsKey, path))
		}, c.Window, "")
	})
	newObjectBtn.Disable()

	updateObjectBtn := widget.NewButtonWithIcon("Update Object", theme.DocumentSaveIcon(), func() {
		openfile.ShowSaveFileDialog("Update Object (Select Folder)", true, c.AllFS, func(fsys fs.FS, path string, fsKey string) {
			if fsys == nil {
				c.Log("Error: No filesystem selected")
				return
			}
			c.Log(fmt.Sprintf("Target folder: vfs:/%s/%s", fsKey, path))
		}, c.Window, "")
	})
	updateObjectBtn.Disable()

	validateObjectBtn := widget.NewButtonWithIcon("Validate Object", theme.ConfirmIcon(), func() {
		srPath := c.GetStorageRootPath()
		objPath := c.GetObjectPath()

		if srPath == "" && objPath == "" {
			dialog.ShowInformation("Validation Info", "To validate an OCFL object, enter the storage root path and an object signature, or select a path directly to the object.", c.Window)
			return
		}
		var signature string
		var path string
		if srPath != "" && !strings.HasPrefix(srPath, "vfs:/") {
			dialog.ShowError(fmt.Errorf("storage root path must start with 'vfs:/': %s", srPath), c.Window)
			return
		}
		if objPath != "" {
			if !strings.HasPrefix(objPath, "vfs:/") {
				path = srPath
				signature = objPath
			} else {
				path = ""
				signature = objPath
			}
		} else {
			path = srPath
			signature = ""
		}

		go func() {
			objSignature, validationWarnings, validationErrors, err := validate.OCFL(context.Background(), c.Vfs, path, signature, c.Logger)
			if err != nil {
				c.Log(fmt.Sprintf("\033[31m[ERROR]\033[0m Validation failed: %v", err))
			} else {
				c.Log("\033[32m[INFO]\033[0m Validation completed successfully")

				errorList := widget.NewList(
					func() int { return len(validationErrors) },
					func() fyne.CanvasObject {
						return container.NewVBox(
							widget.NewLabel(""),
							widget.NewLabel(""),
						)
					},
					func(i widget.ListItemID, o fyne.CanvasObject) {
						vBox := o.(*fyne.Container)
						codeLabel := vBox.Objects[0].(*widget.Label)
						refLabel := vBox.Objects[1].(*widget.Label)

						codeLabel.SetText(fmt.Sprintf("[%s] %s", validationErrors[i].Code, validationErrors[i].Description))
						refLabel.SetText(validationErrors[i].Context)
						refLabel.TextStyle = fyne.TextStyle{Italic: true}
					},
				)
				warningList := widget.NewList(
					func() int { return len(validationWarnings) },
					func() fyne.CanvasObject {
						return container.NewVBox(
							widget.NewLabel(""),
							widget.NewLabel(""),
						)
					},
					func(i widget.ListItemID, o fyne.CanvasObject) {
						vBox := o.(*fyne.Container)
						codeLabel := vBox.Objects[0].(*widget.Label)
						refLabel := vBox.Objects[1].(*widget.Label)

						codeLabel.SetText(fmt.Sprintf("[%s] %s", validationWarnings[i].Code, validationWarnings[i].Description))
						refLabel.SetText(validationWarnings[i].Context)
						refLabel.TextStyle = fyne.TextStyle{Italic: true}
					},
				)

				tabs := container.NewAppTabs(
					container.NewTabItem(fmt.Sprintf("Errors (%d)", len(validationErrors)), errorList),
					container.NewTabItem(fmt.Sprintf("Warnings (%d)", len(validationWarnings)), warningList),
				)

				d := dialog.NewCustom(objSignature, "Close", container.NewStack(tabs), c.Window)
				d.Resize(fyne.NewSize(600, 400))
				d.Show()
			}
		}()
	})

	settingsBtn := widget.NewButtonWithIcon("Settings", theme.SettingsIcon(), func() { c.Log("Action: Settings") })
	settingsBtn.Disable()

	wrapBtn := func(b *widget.Button) fyne.CanvasObject {
		mb := newMultiLineButton(b.Text, b.Icon, b.OnTapped)
		// Wir nutzen einen Standard-Button als Hintergrund, um das Look & Feel zu erhalten
		btn := widget.NewButton("", b.OnTapped)
		if b.Disabled() {
			btn.Disable()
		}
		return container.NewStack(btn, mb)
	}

	// Layout for buttons - Grid with 8 columns for multi-line appearance
	buttonBox := container.NewGridWithColumns(8,
		wrapBtn(createBtn),
		wrapBtn(extractBtn),
		wrapBtn(metadataBtn),
		wrapBtn(newObjectBtn),
		wrapBtn(updateObjectBtn),
		wrapBtn(validateObjectBtn),
		wrapBtn(settingsBtn),
		wrapBtn(exitBtn),
	)

	// Combine new input layout with the existing button grid
	fullHeader := container.NewVBox(
		topLayout,
		buttonBox,
	)

	// Main layout: Buttons on top, Terminal at the bottom
	// We use VSplit so the user can still resize the terminal area,
	// but the terminal is at the bottom and buttons are on top.
	content := container.NewVSplit(
		fullHeader,
		container.NewScroll(c.LogWidget),
	)
	content.Offset = 0.2 // Initial split ratio: buttons take less space

	w.SetContent(content)
	w.Resize(fyne.NewSize(800, 600))

	return c
}

// Log adds a message to the log widget
func (c *Cockpit) Log(msg string) {
	_, _ = c.logWriter.Write([]byte(msg + "\n"))
}

// IsConsoleReady checks if the terminal widget is ready to receive logs
func (c *Cockpit) IsConsoleReady() bool {
	if !c.logOnce {
		select {
		case <-c.logReady:
			c.logOnce = true
		default:
			return false
		}
	}
	// Wenn das Fenster bereits sichtbar ist, betrachten wir die Konsole als bereit.
	// Da Fyne Fenstersichtbarkeit oft erst spät korrekt meldet, setzen wir logActive
	// auch wenn Show() direkt aufgerufen wurde (was in Cockpit.Show() passiert).
	return c.logActive
}

// GetLogWriter returns an io.Writer that writes to the log widget
func (c *Cockpit) GetLogWriter() io.Writer {
	return c.logWriter
}

// Show displays the cockpit window
func (c *Cockpit) Show() {
	c.logActive = true // Force active when shown
	c.Window.Show()
}

// GetStorageRootPath returns the text from the storage root entry field
func (c *Cockpit) GetStorageRootPath() string {
	if c.storageRootEntry == nil {
		return ""
	}
	return c.storageRootEntry.Text
}

// GetObjectPath returns the text from the object entry field
func (c *Cockpit) GetObjectPath() string {
	if c.objectEntry == nil {
		return ""
	}
	return c.objectEntry.Text
}
