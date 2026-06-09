package main

import (
	"context"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"time"

	"emperror.dev/errors"
	"fyne.io/fyne/v2/app"
	"github.com/ocfl-archive/filesystem/pkg/vfsrw"
	"github.com/ocfl-archive/gocfl-cli/config"
	"github.com/ocfl-archive/gocfl-gui/cockpit"
	"github.com/ocfl-archive/gocfl-gui/theme"
	"github.com/ocfl-archive/gocfl/v3/pkg/ocfl"
	"github.com/ocfl-archive/gocfl/v3/pkg/ocfl/version"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/pkgerrors"
)

var configFile = flag.String("config", "", "Path to the config file")

func main() {

	conf, err := config.LoadGOCFLConfig(*configFile)
	if err != nil {
		log.Fatal(errors.Errorf("cannot load configuration from '%s': %v", *configFile, err))
	}

	// Create the Fyne application with a unique ID to avoid Preferences API error
	myApp := app.NewWithID("com.ocfl-archive.gocfl-gui")

	// Apply custom high contrast theme
	myApp.Settings().SetTheme(&theme.HighContrastDisabledTheme{})

	// Initialize the cockpit
	cp := cockpit.NewCockpit(myApp)
	// Example: write to the log via io.Writer
	logWriter := cp.GetLogWriter()

	zerolog.ErrorStackMarshaler = pkgerrors.MarshalStack
	_logger := zerolog.New(zerolog.NewConsoleWriter(func(w *zerolog.ConsoleWriter) {
		w.TimeFormat = time.RFC3339
		w.Out = logWriter
	}))
	l2 := _logger.With().Timestamp().Logger()
	logger := ocfl.NewOCFLLogger(context.TODO(), &l2, nil, version.Version1_1, nil)
	cp.Logger = logger

	if conf.VFS == nil {
		conf.VFS = vfsrw.Config{}
	}
	vfs, err := vfsrw.NewFS(conf.VFS, logger.Logger())
	if err != nil {
		log.Fatal("Could not create filesystem: " + err.Error())
	}
	if err := vfsrw.AddLocal(vfs, nil); err != nil {
		log.Fatal("Could not add local filesystem: " + err.Error())
	}

	var allFS = map[string]fs.FS{}
	for _, fsName := range vfs.GetFSNames() {
		allFS[fsName], err = fs.Sub(vfs, fmt.Sprintf("vfs:/%s", fsName))
		if err != nil {
			log.Fatal("Could not create sub filesystem: " + err.Error())
		}
	}
	cp.AllFS = allFS
	cp.Vfs = vfs
	// Show window and run the app
	_, _ = fmt.Fprintln(logWriter, "Welcome to gocfl-gui Cockpit!\n")
	cp.Show()
	myApp.Run()
}
