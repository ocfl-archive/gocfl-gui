package openfile

import (
	"io/fs"
	"sort"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
	"github.com/ocfl-archive/gocfl-gui/pkg/fsuri"
)

type FSPath struct {
	FS   fs.FS
	Path string
}

// OpenFileDialog is a dialog that allows selecting a file or folder from various filesystems.
// It uses Fyne's native dialogs for the "local" filesystem and a custom browser for others (VFS).
type OpenFileDialog struct {
	allFS       map[string]fs.FS
	currentFS   fs.FS
	currentPath string
	fsKeys      []string
	selectedFS  string

	window     fyne.Window
	dialog     dialog.Dialog
	onSelected func(fsys fs.FS, path string, fsKey string)
	onClosed   func()

	// UI Components
	pathEntry *widget.Entry
	fileTree  *widget.Tree

	uriCache map[widget.TreeNodeID]fyne.URI
}

func NewOpenFileDialog(allFS map[string]fs.FS, onSelected func(fsys fs.FS, path string, fsKey string), window fyne.Window) *OpenFileDialog {
	keys := make([]string, 0, len(allFS))
	for k := range allFS {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	d := &OpenFileDialog{
		allFS:       allFS,
		fsKeys:      keys,
		window:      window,
		onSelected:  onSelected,
		currentPath: ".",
		uriCache:    make(map[widget.TreeNodeID]fyne.URI),
	}

	d.setupUI()
	return d
}

func (d *OpenFileDialog) getURI(id widget.TreeNodeID) fyne.URI {
	if uri, ok := d.uriCache[id]; ok {
		return uri
	}
	uriStr := id
	if uriStr == "" {
		uriStr = "vfs:/"
	}

	// Root is special and does not need Stat or complex parsing
	if uriStr == "vfs:/" || uriStr == "vfs:" {
		uri := fsuri.NewRootURI(d.allFS)
		d.uriCache[id] = uri
		return uri
	}

	uri, err := fsuri.ParseURI(uriStr, d.allFS)
	if err != nil {
		return nil
	}
	d.uriCache[id] = uri
	return uri
}

func (d *OpenFileDialog) setupUI() {
	d.currentPath = ""
	d.pathEntry = widget.NewEntry()
	d.pathEntry.SetText("vfs:/")
	d.pathEntry.Disable()

	d.fileTree = widget.NewTree(
		func(id widget.TreeNodeID) []widget.TreeNodeID {
			uri := d.getURI(id)
			if uri == nil {
				return nil
			}
			luri, ok := uri.(fyne.ListableURI)
			if !ok {
				return nil
			}
			list, err := luri.List()
			if err != nil {
				return nil
			}
			uids := make([]widget.TreeNodeID, 0, len(list))
			for _, u := range list {
				// Prevent infinite recursion by ensuring we don't list ourselves as a child
				uid := u.String()
				if uid != id {
					d.uriCache[uid] = u // Cache the child URI immediately
					uids = append(uids, uid)
				}
			}
			return uids
		},
		func(id widget.TreeNodeID) bool {
			uri := d.getURI(id)
			if uri == nil {
				return false
			}
			_, ok := uri.(fyne.ListableURI)
			return ok
		},
		func(branch bool) fyne.CanvasObject {
			icon := widget.NewIcon(theme.FolderIcon())
			if !branch {
				icon.SetResource(theme.FileIcon())
			}
			return container.NewHBox(icon, widget.NewLabel("template"))
		},
		func(id widget.TreeNodeID, branch bool, obj fyne.CanvasObject) {
			box := obj.(*fyne.Container)
			icon := box.Objects[0].(*widget.Icon)
			label := box.Objects[1].(*widget.Label)

			uri := d.getURI(id)
			if uri == nil {
				label.SetText("Error")
				return
			}

			if branch {
				icon.SetResource(theme.FolderIcon())
			} else {
				icon.SetResource(theme.FileIcon())
			}
			label.SetText(uri.Name())
		},
	)

	d.fileTree.OnSelected = func(id widget.TreeNodeID) {
		if id == "" || id == "vfs:/" {
			d.pathEntry.SetText("vfs:/")
			d.currentPath = id
			return
		}
		d.currentPath = id
		uri := d.getURI(id)
		if uri != nil {
			d.pathEntry.SetText(uri.String()) // Zeige die vollständige URI
			// Nach rechts scrollen, damit das Ende sichtbar ist
			d.pathEntry.CursorColumn = len(d.pathEntry.Text)
			d.pathEntry.Refresh()

			// Update currentFS based on URI Authority (fsKey)
			authority := uri.Authority()
			if authority != "" {
				d.currentFS = d.allFS[authority]
				d.selectedFS = authority
			}

			// Automatisch aufklappen, wenn es ein Ordner ist
			if _, ok := uri.(fyne.ListableURI); ok {
				// Schließe andere Zweige auf der gleichen Ebene, um die Übersicht zu behalten
				// Wir holen uns den Parent und schließen alle seine Kinder außer dem aktuellen Pfad
				// In diesem einfachen Ansatz klappen wir ihn einfach nur auf.
				d.fileTree.OpenBranch(id)
			}
		}
	}

	d.fileTree.OnBranchOpened = func(id widget.TreeNodeID) {
		// Punkt 2: Exklusiv-Fokus implementieren.
		// Wenn ein Ordner geöffnet wird, schließen wir alle anderen Ordner auf derselben Ebene.
		uri := d.getURI(id)
		if uri == nil {
			return
		}

		// Ermittle den Parent-Pfad
		uriStr := uri.String()
		parentID := ""

		if uriStr != "vfs:/" && uriStr != "vfs:" {
			// Bei vfs:/host/path ist der Parent vfs:/host oder vfs:/
			lastSlash := strings.LastIndex(strings.TrimSuffix(uriStr, "/"), "/")
			if lastSlash > strings.Index(uriStr, ":")+1 {
				parentID = uriStr[:lastSlash]
			} else {
				parentID = "vfs:/"
			}
		}

		// Holen wir uns alle Kinder des Parents (die Geschwister dieses Knotens)
		parentURI := d.getURI(parentID)
		if parentURI == nil {
			return
		}

		luri, ok := parentURI.(fyne.ListableURI)
		if !ok {
			return
		}

		siblings, err := luri.List()
		if err != nil {
			return
		}

		// Schließe alle Geschwister, außer dem aktuell geöffneten Knoten
		for _, s := range siblings {
			sid := s.String()
			if sid != id {
				d.fileTree.CloseBranch(sid)
			}
		}
	}

	d.fileTree.OnUnselected = func(id widget.TreeNodeID) {
		// Optional: what happens when unselected
	}

	// Double click or similar could trigger selection, but Fyne Tree doesn't have OnDoubleClicked directly easily
	// We use a select button for the currently highlighted item
	confirmBtn := widget.NewButtonWithIcon("Select", theme.ConfirmIcon(), func() {
		if d.currentPath != "" {
			uri := d.getURI(d.currentPath)
			if uri != nil {
				// If it's the root or a filesystem node without path, we might need to handle it
				if uri.Scheme() == "vfs" && uri.Authority() != "" {
					if d.selectedFS == "local" && uri.Path() == "." {
						d.showNativeDialog()
						return
					}
					d.onSelected(d.currentFS, uri.Path(), d.selectedFS)
					if d.dialog != nil {
						d.dialog.Hide()
					}
				}
			}
		}
	})

	top := container.NewBorder(nil, nil, nil, confirmBtn, d.pathEntry)

	content := container.NewBorder(top, nil, nil, nil, container.NewPadded(d.fileTree))

	d.fileTree.OpenBranch("")
	d.dialog = dialog.NewCustom("Open File", "Cancel", content, d.window)
	d.dialog.Resize(fyne.NewSize(600, 400))
}

func (d *OpenFileDialog) showNativeDialog() {
	// For the local filesystem, we prefer Fyne's native dialogs as they provide a better UX.
	// Since Fyne has separate dialogs for files and folders, we let the user choose first.
	content := container.NewVBox(
		widget.NewLabel("Choose what you want to open in local filesystem:"),
		container.NewHBox(
			layout.NewSpacer(),
			widget.NewButtonWithIcon("Select File", theme.FileIcon(), func() {
				dialog.ShowFileOpen(func(reader fyne.URIReadCloser, err error) {
					if err != nil || reader == nil {
						return
					}
					defer reader.Close()
					d.onSelected(d.currentFS, reader.URI().Path(), d.selectedFS)
					d.dialog.Hide()
				}, d.window)
			}),
			widget.NewButtonWithIcon("Select Folder", theme.FolderOpenIcon(), func() {
				dialog.ShowFolderOpen(func(l fyne.ListableURI, err error) {
					if err != nil || l == nil {
						return
					}
					d.onSelected(d.currentFS, l.Path(), d.selectedFS)
					d.dialog.Hide()
				}, d.window)
			}),
			layout.NewSpacer(),
		),
	)

	nativeChoice := dialog.NewCustom("Native Local Dialog", "Cancel", content, d.window)
	nativeChoice.Show()
}

func (d *OpenFileDialog) refresh() {
	d.fileTree.Refresh()
}

func (d *OpenFileDialog) Show() {
	d.dialog.Show()
}

// ShowOpenFileDialog is a helper function to create and show the dialog
func ShowOpenFileDialog(allFS map[string]fs.FS, onSelected func(fsys fs.FS, path string, fsKey string), window fyne.Window) {
	d := NewOpenFileDialog(allFS, onSelected, window)
	d.Show()
}
