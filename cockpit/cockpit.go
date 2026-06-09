package cockpit

import (
	"fmt"
	"io"
	"io/fs"
	"os"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
	"github.com/fyne-io/terminal"
	"github.com/ocfl-archive/gocfl-gui/pkg/openfile"
)

// Cockpit represents the main GUI structure for gocfl-gui
type Cockpit struct {
	Window     fyne.Window
	LogWidget  *terminal.Terminal
	pipeWriter io.WriteCloser
	logWriter  io.Writer
	logActive  bool
	logReady   chan struct{}
	logOnce    bool
	AllFS      map[string]fs.FS
}

type cockpitWriter struct {
	c *Cockpit
}

type nopWriteCloser struct {
	io.Writer
}

func (nopWriteCloser) Close() error { return nil }

func (w *cockpitWriter) Write(p []byte) (n int, err error) {
	if w.c.IsConsoleReady() {
		w.c.pipeWriter.Write(p)
	}
	return os.Stdout.Write(p)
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

	newObjectBtn := widget.NewButtonWithIcon("New Object", theme.ContentAddIcon(), func() { c.Log("Action: New Object") })
	newObjectBtn.Disable()

	updateObjectBtn := widget.NewButtonWithIcon("Update Object", theme.DocumentSaveIcon(), func() { c.Log("Action: Update Object") })
	updateObjectBtn.Disable()

	validateObjectBtn := widget.NewButtonWithIcon("Validate Object", theme.ConfirmIcon(), func() {
		openfile.ShowOpenFileDialog(c.AllFS, func(fsys fs.FS, path string, fsKey string) {
			if fsys == nil {
				c.Log("Error: No filesystem selected")
				return
			}
			c.Log(fmt.Sprintf("Selected file: vfs:/%s/%s", fsKey, path))
		}, c.Window)
	})

	settingsBtn := widget.NewButtonWithIcon("Settings", theme.SettingsIcon(), func() { c.Log("Action: Settings") })
	settingsBtn.Disable()

	quitBtn := widget.NewButtonWithIcon("Quit", theme.LogoutIcon(), func() {
		app.Quit()
	})

	// Layout for buttons
	buttonBox := container.NewVBox(
		createBtn,
		extractBtn,
		metadataBtn,
		newObjectBtn,
		updateObjectBtn,
		validateObjectBtn,
		settingsBtn,
		widget.NewSeparator(),
		quitBtn,
	)

	// Main layout: Buttons on the left, Log on the right
	content := container.NewHSplit(
		buttonBox,
		c.LogWidget,
	)
	content.Offset = 0.3 // Set initial split ratio

	w.SetContent(content)
	w.Resize(fyne.NewSize(800, 600))

	return c
}

// Log adds a message to the log widget
func (c *Cockpit) Log(msg string) {
	_, _ = c.logWriter.Write([]byte(msg + "\r\n"))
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
