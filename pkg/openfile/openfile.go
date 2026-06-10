package openfile

import (
	"io/fs"
	"sort"
	"strings"
	"sync"

	"emperror.dev/errors"
	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/driver/desktop"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/theme"
	"fyne.io/fyne/v2/widget"
)

type FSPath struct {
	FS   fs.FS
	Path string
}

type FileMode int

const (
	OpenFile FileMode = iota
	OpenFolder
	SaveFile
	SaveFolder
)

// OpenFileDialog is a dialog that allows selecting a file or folder from various filesystems.
// It uses Fyne's native dialogs for the "local" filesystem and a custom browser for others (VFS).
type OpenFileDialog struct {
	allFS       map[string]fs.FS
	currentFS   fs.FS
	currentPath string
	fsKeys      []string
	selectedFS  string
	mode        FileMode
	title       string
	initialID   widget.TreeNodeID

	window     fyne.Window
	pickerWin  fyne.Window
	onSelected func(fsys fs.FS, path string, fsKey string)
	onClosed   func()

	// UI Components
	pathEntry *widget.Entry
	nameEntry *widget.Entry
	fileTree  *widget.Tree
	fileList  *widget.List
	fileData  []fs.DirEntry
	progress  *widget.ProgressBarInfinite
	overlay   *fyne.Container

	childCache  map[widget.TreeNodeID][]widget.TreeNodeID
	branchCache map[widget.TreeNodeID]bool
	dirCache    map[widget.TreeNodeID][]fs.DirEntry

	mu sync.RWMutex
}

var (
	lastSelectedID widget.TreeNodeID
	lastSelectedMu sync.Mutex
)

func NewOpenFileDialog(allFS map[string]fs.FS, onSelected func(fsys fs.FS, path string, fsKey string), window fyne.Window, initialID string) *OpenFileDialog {
	return NewFileDialog("Open File", OpenFile, allFS, onSelected, window, initialID)
}

func NewFileDialog(title string, mode FileMode, allFS map[string]fs.FS, onSelected func(fsys fs.FS, path string, fsKey string), window fyne.Window, initialID string) *OpenFileDialog {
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
		currentPath: "",
		mode:        mode,
		title:       title,
		initialID:   widget.TreeNodeID(initialID),
		childCache:  make(map[widget.TreeNodeID][]widget.TreeNodeID),
		branchCache: make(map[widget.TreeNodeID]bool),
		dirCache:    make(map[widget.TreeNodeID][]fs.DirEntry),
	}

	d.setupUI()

	return d
}

func (d *OpenFileDialog) splitID(id widget.TreeNodeID) (fsKey, path string) {
	if id == "" || id == "root" {
		return "", ""
	}
	parts := strings.SplitN(id, ":", 2)
	if len(parts) == 1 {
		return parts[0], "."
	}
	return parts[0], parts[1]
}

type waitOverlay struct {
	widget.BaseWidget
	onTapped func()
}

func (w *waitOverlay) CreateRenderer() fyne.WidgetRenderer {
	return widget.NewSimpleRenderer(container.NewMax())
}

func (w *waitOverlay) Cursor() desktop.Cursor {
	return desktop.PointerCursor
}

func (w *waitOverlay) Tapped(_ *fyne.PointEvent) {
	if w.onTapped != nil {
		w.onTapped()
	}
}

func (d *OpenFileDialog) setWaitCursor(wait bool) {
	if d.progress == nil || d.overlay == nil {
		return
	}
	if wait {
		d.overlay.Show()
		d.progress.Start()
	} else {
		d.progress.Stop()
		d.overlay.Hide()
	}
}

func (d *OpenFileDialog) getParentID(id widget.TreeNodeID) widget.TreeNodeID {
	if id == "" || id == "root" {
		return ""
	}
	fsKey, p := d.splitID(id)
	if p == "." || p == "" {
		return "root"
	}
	lastSlash := strings.LastIndex(p, "/")
	if lastSlash == -1 {
		return fsKey
	}
	return fsKey + ":" + p[:lastSlash]
}

func (d *OpenFileDialog) ensurePath(id widget.TreeNodeID) {
	if id == "" || id == "root" {
		return
	}
	if d.fileTree.IsBranchOpen(id) {
		return
	}
	parent := d.getParentID(id)
	if parent != "" {
		d.ensurePath(parent)
		d.fileTree.OpenBranch(parent)
	}
}

func (d *OpenFileDialog) setupUI() {
	d.currentPath = ""
	d.pathEntry = widget.NewEntry()
	d.pathEntry.SetText("vfs:/")
	d.pathEntry.OnSubmitted = func(s string) {
		if !strings.HasPrefix(s, "vfs:/") {
			return
		}
		trimmed := strings.TrimPrefix(s, "vfs:/")
		if trimmed == "" {
			d.fileTree.Select("")
			return
		}
		parts := strings.SplitN(trimmed, "/", 2)
		fsKey := parts[0]
		p := ""
		if len(parts) > 1 {
			p = parts[1]
		}

		d.mu.RLock()
		_, ok := d.allFS[fsKey]
		d.mu.RUnlock()
		if !ok {
			return
		}

		id := fsKey
		if p != "" {
			id = fsKey + ":" + p
		}

		// Den Pfad im Baum öffnen und selektieren
		d.ensurePath(id)
		d.fileTree.Select(id)
	}

	d.nameEntry = widget.NewEntry()
	d.nameEntry.SetPlaceHolder("Enter name...")
	if d.mode == OpenFile || d.mode == OpenFolder {
		d.nameEntry.Hide()
	}

	d.fileList = widget.NewList(
		func() int {
			d.mu.RLock()
			defer d.mu.RUnlock()
			return len(d.fileData)
		},
		func() fyne.CanvasObject {
			icon := widget.NewIcon(theme.FileIcon())
			label := widget.NewLabel("template")
			label.Truncation = fyne.TextTruncateEllipsis
			label.Wrapping = fyne.TextWrapOff
			label.TextStyle = fyne.TextStyle{TabWidth: 4} // Just to ensure some style
			c := container.NewBorder(nil, nil, icon, nil, label)
			return c
		},
		func(id widget.ListItemID, obj fyne.CanvasObject) {
			d.mu.RLock()
			if id >= len(d.fileData) {
				d.mu.RUnlock()
				return
			}
			entry := d.fileData[id]
			d.mu.RUnlock()

			box := obj.(*fyne.Container)
			label := box.Objects[0].(*widget.Label)
			icon := box.Objects[1].(*widget.Icon)

			if entry.IsDir() {
				icon.SetResource(theme.FolderIcon())
			} else {
				icon.SetResource(theme.FileIcon())
			}
			label.SetText(entry.Name())
		},
	)
	d.fileList.OnSelected = func(id widget.ListItemID) {
		d.mu.RLock()
		if id >= len(d.fileData) {
			d.mu.RUnlock()
			return
		}
		entry := d.fileData[id]
		fsKey := d.selectedFS
		p := d.currentPath
		d.mu.RUnlock()

		_, path := d.splitID(p)
		childPath := entry.Name()
		if path != "." && path != "" {
			childPath = strings.TrimSuffix(path, "/") + "/" + childPath
		}
		childID := fsKey + ":" + childPath

		if entry.IsDir() {
			d.setWaitCursor(true)
			d.ensurePath(childID)
			d.fileTree.Select(childID)
			d.setWaitCursor(false)
		} else {
			d.mu.Lock()
			d.currentPath = childID
			d.mu.Unlock()
			d.pathEntry.SetText("vfs:/" + fsKey + "/" + strings.TrimPrefix(childPath, "./"))
			if d.mode == SaveFile || d.mode == SaveFolder {
				d.nameEntry.SetText(entry.Name())
			}
		}
	}

	d.fileTree = widget.NewTree(
		func(id widget.TreeNodeID) []widget.TreeNodeID {
			d.mu.RLock()
			uids, cached := d.childCache[id]
			d.mu.RUnlock()
			if cached {
				return uids
			}

			if id == "" || id == "root" {
				uids = make([]widget.TreeNodeID, 0, len(d.fsKeys))
				for _, k := range d.fsKeys {
					uids = append(uids, k)
				}
				d.mu.Lock()
				d.childCache[id] = uids
				d.mu.Unlock()
				return uids
			}

			// Strategie: Nur wenn der Zweig explizit geöffnet ist, lesen wir nach.
			// Dies verhindert, dass Fyne's findPath (aufgerufen durch ScrollTo/Select)
			// ungefragte Verzeichnisse scannt, die noch nicht vom User geöffnet wurden.
			if !d.fileTree.IsBranchOpen(id) {
				return nil
			}

			fsKey, p := d.splitID(id)
			fsys, ok := d.allFS[fsKey]
			if !ok {
				return nil
			}

			d.mu.RLock()
			entries, cached := d.dirCache[id]
			d.mu.RUnlock()

			if !cached {
				var err error
				entries, err = fs.ReadDir(fsys, p)
				if err != nil {
					return nil
				}
				d.mu.Lock()
				d.dirCache[id] = entries
				d.mu.Unlock()
			}

			// Sort: Directories first, then case-insensitive alphabetically
			sort.Slice(entries, func(i, j int) bool {
				if entries[i].IsDir() && !entries[j].IsDir() {
					return true
				}
				if !entries[i].IsDir() && entries[j].IsDir() {
					return false
				}
				return strings.ToLower(entries[i].Name()) < strings.ToLower(entries[j].Name())
			})

			uids = make([]widget.TreeNodeID, 0, len(entries))
			d.mu.Lock()
			d.fileData = entries // Aktualisiere die Dateiliste für den aktuell selektierten Ordner
			for _, e := range entries {
				childPath := e.Name()
				if p != "." && p != "" {
					childPath = strings.TrimSuffix(p, "/") + "/" + childPath
				}
				childID := fsKey + ":" + childPath

				// Skip system directories and files
				if e.IsDir() && (strings.HasPrefix(e.Name(), "$") || strings.HasPrefix(e.Name(), ".")) {
					continue
				}

				uids = append(uids, childID)

				// Information "Ist Branch" direkt in den branchCache legen, um spätere Stat-Aufrufe zu sparen
				d.branchCache[childID] = e.IsDir()
			}

			d.childCache[id] = uids
			d.mu.Unlock()

			// Nur wenn dieser Ordner auch der aktuell selektierte ist, Liste refreshen
			d.mu.RLock()
			cp := d.currentPath
			d.mu.RUnlock()
			if cp == id {
				d.fileList.Refresh()
				d.fileList.UnselectAll()
			}

			return uids
		},
		func(id widget.TreeNodeID) bool {
			d.mu.RLock()
			if isBranch, ok := d.branchCache[id]; ok {
				d.mu.RUnlock()
				return isBranch
			}
			d.mu.RUnlock()

			if id == "" || id == "root" {
				return true
			}
			fsKey, p := d.splitID(id)
			fsys, ok := d.allFS[fsKey]
			if !ok {
				return false
			}

			if p == "." || p == "" {
				return true
			}

			fi, err := fs.Stat(fsys, p)
			if err != nil {
				return false
			}
			isBranch := fi.IsDir()

			d.mu.Lock()
			d.branchCache[id] = isBranch
			d.mu.Unlock()
			return isBranch
		},
		func(branch bool) fyne.CanvasObject {
			icon := widget.NewIcon(theme.FolderIcon())
			if !branch {
				icon.SetResource(theme.FileIcon())
			}
			label := widget.NewLabel("template")
			label.Truncation = fyne.TextTruncateEllipsis
			label.Wrapping = fyne.TextWrapOff
			c := container.NewBorder(nil, nil, icon, nil, label)
			return c
		},
		func(id widget.TreeNodeID, branch bool, obj fyne.CanvasObject) {
			box := obj.(*fyne.Container)
			label := box.Objects[0].(*widget.Label)
			icon := box.Objects[1].(*widget.Icon)

			fsKey, p := d.splitID(id)
			name := id
			if id == "" || id == "root" {
				name = "root"
			} else if p == "." || p == "" {
				name = fsKey
			} else {
				lastSlash := strings.LastIndex(p, "/")
				if lastSlash != -1 {
					name = p[lastSlash+1:]
				} else {
					name = p
				}
			}

			// Sanitize name for Harfbuzz
			name = strings.Map(func(r rune) rune {
				if r < 32 || (r >= 127 && r < 160) {
					return -1
				}
				return r
			}, name)
			if name == "" {
				name = " "
			}

			if branch {
				icon.SetResource(theme.FolderIcon())
			} else {
				icon.SetResource(theme.FileIcon())
			}
			label.SetText(name)
		},
	)

	d.fileTree.OnSelected = func(id widget.TreeNodeID) {
		d.mu.Lock()
		d.currentPath = id
		d.mu.Unlock()

		if id == "" || id == "root" {
			d.pathEntry.SetText("vfs:/")
			d.mu.Lock()
			d.fileData = nil
			d.mu.Unlock()
			d.fileList.Refresh()
			return
		}

		fsKey, p := d.splitID(id)
		d.pathEntry.SetText("vfs:/" + fsKey + "/" + strings.TrimPrefix(p, "./"))
		d.pathEntry.Refresh()

		d.mu.Lock()
		d.currentFS = d.allFS[fsKey]
		d.selectedFS = fsKey
		d.mu.Unlock()

		// Wenn es ein Ordner ist, laden wir seinen Inhalt für die Dateiliste rechts
		isDir := false
		d.mu.RLock()
		if ib, ok := d.branchCache[id]; ok {
			isDir = ib
		}
		d.mu.RUnlock()

		if isDir || id == fsKey {
			// Immer den zuletzt aktiven Ordner merken (keine Dateien)
			lastSelectedMu.Lock()
			lastSelectedID = id
			lastSelectedMu.Unlock()

			d.mu.RLock()
			entries, cached := d.dirCache[id]
			d.mu.RUnlock()

			if !cached {
				d.setWaitCursor(true)
				var err error
				entries, err = fs.ReadDir(d.currentFS, p)
				d.setWaitCursor(false)
				if err == nil {
					d.mu.Lock()
					d.dirCache[id] = entries
					d.mu.Unlock()
				}
			}

			if entries != nil {
				// Sort: Directories first, then case-insensitive alphabetically
				sort.Slice(entries, func(i, j int) bool {
					if entries[i].IsDir() && !entries[j].IsDir() {
						return true
					}
					if !entries[i].IsDir() && entries[j].IsDir() {
						return false
					}
					return strings.ToLower(entries[i].Name()) < strings.ToLower(entries[j].Name())
				})
				d.mu.Lock()
				d.fileData = entries
				d.mu.Unlock()
				d.fileList.Refresh()
				d.fileList.UnselectAll()
			}
		} else {
			// Es ist eine Datei, wir könnten den Inhalt des übergeordneten Ordners anzeigen,
			// aber normalerweise zeigt man in dieser Ansicht rechts die Dateien DES selektierten Ordners.
			// Wenn eine Datei selektiert ist, bleibt die Liste des Ordners stehen.
		}

		// In Save-Modi den Dateinamen ins nameEntry übernehmen, wenn eine Datei ausgewählt wurde
		if (d.mode == SaveFile || d.mode == SaveFolder) && id != "" {
			fsys, ok := d.allFS[fsKey]
			if ok {
				fi, err := fs.Stat(fsys, p)
				if err == nil && !fi.IsDir() {
					lastSlash := strings.LastIndex(p, "/")
					name := p
					if lastSlash != -1 {
						name = p[lastSlash+1:]
					}
					d.nameEntry.SetText(name)
				}
			}
		}

		// Automatisch aufklappen, wenn es ein Ordner ist
		// Fyne Tree ruft bei Select intern bereits ScrollTo -> openBranches -> findPath auf.
		// Ein zusätzliches OpenBranch hier ist redundant und triggert teure interne Traversierungen.
	}

	d.fileTree.OnBranchOpened = func(id widget.TreeNodeID) {
		// Automatisch selektieren, wenn ein Ordner aufgeklappt wird
		d.fileTree.Select(id)

		// Exklusiv-Fokus implementieren.
		// Wenn ein Ordner geöffnet wird, schließen wir alle anderen Ordner auf derselben Ebene.
		if id == "" || id == "root" {
			return
		}

		d.mu.RLock()
		parentID := d.getParentID(id)
		siblings := d.childCache[parentID]
		d.mu.RUnlock()

		// Falls nicht im Cache (unwahrscheinlich, da wir gerade einen Kind-Knoten geöffnet haben),
		// dann verzichten wir auf das Schließen der Geschwister, statt neu zu lesen.
		if len(siblings) == 0 {
			return
		}

		// Schließe alle Geschwister, außer dem aktuell geöffneten Knoten
		for _, sid := range siblings {
			if sid != id {
				func(sid widget.TreeNodeID) {
					defer func() { recover() }()
					d.fileTree.CloseBranch(sid)
				}(sid)
			}
		}
	}

	d.fileTree.OnUnselected = func(id widget.TreeNodeID) {
		// Optional: what happens when unselected
	}

	// Double click or similar could trigger selection, but Fyne Tree doesn't have OnDoubleClicked directly easily
	// We use a select button for the currently highlighted item
	confirmBtn := widget.NewButtonWithIcon("Select", theme.ConfirmIcon(), func() {
		d.mu.RLock()
		id := d.currentPath
		d.mu.RUnlock()
		if id != "" && id != "root" {
			fsKey, p := d.splitID(id)
			fsys, ok := d.allFS[fsKey]
			if !ok {
				return
			}

			if fsKey == "local" && (p == "." || p == "") {
				d.showNativeDialog()
				return
			}

			resPath := p
			if d.mode == SaveFile || d.mode == SaveFolder {
				name := d.nameEntry.Text
				if name == "" {
					dialog.ShowError(errors.New("Please enter a name"), d.window)
					return
				}

				fi, err := fs.Stat(fsys, p)
				isDir := err == nil && fi.IsDir()

				// Wenn ein Ordner ausgewählt ist, hänge den Namen an
				if isDir {
					if resPath == "." || resPath == "" {
						resPath = name
					} else {
						resPath = strings.TrimSuffix(resPath, "/") + "/" + name
					}
				} else {
					// Wenn eine Datei ausgewählt ist, ersetze sie durch das neue Ziel (im gleichen Ordner)
					parent := "."
					lastSlash := strings.LastIndex(resPath, "/")
					if lastSlash != -1 {
						parent = resPath[:lastSlash]
					}
					if parent == "." {
						resPath = name
					} else {
						resPath = parent + "/" + name
					}
				}
			}

			d.onSelected(fsys, resPath, fsKey)
			if d.pickerWin != nil {
				d.pickerWin.Close()
			}
		}
	})

	d.fileTree.OpenBranch("")
	d.fileTree.OpenBranch("root")

	lID := d.initialID
	if lID == "" {
		lastSelectedMu.Lock()
		lID = lastSelectedID
		lastSelectedMu.Unlock()
	}

	if lID != "" {
		d.ensurePath(lID)
		d.fileTree.Select(lID)
	}

	split := container.NewHSplit(d.fileTree, d.fileList)
	split.Offset = 0.3

	top := container.NewBorder(nil, nil, nil, confirmBtn, d.pathEntry)
	var mainContent fyne.CanvasObject
	if d.mode == SaveFile || d.mode == SaveFolder {
		nameBox := container.NewBorder(nil, nil, widget.NewLabel("Name: "), nil, d.nameEntry)
		mainContent = container.NewBorder(top, nameBox, nil, nil, split)
	} else {
		mainContent = container.NewBorder(top, nil, nil, nil, split)
	}

	d.pickerWin = fyne.CurrentApp().NewWindow(d.title)

	d.progress = widget.NewProgressBarInfinite()

	// Overlay Container für den Fortschrittsbalken und Cursor-Änderung
	wo := &waitOverlay{}
	d.overlay = container.NewStack(wo, container.NewVBox(d.progress))
	d.overlay.Hide()

	contentWithProgress := container.NewStack(mainContent, d.overlay)

	d.pickerWin.SetContent(contentWithProgress)
	d.pickerWin.Resize(fyne.NewSize(800, 600))
}

func (d *OpenFileDialog) showNativeDialog() {
	// For the local filesystem, we prefer Fyne's native dialogs as they provide a better UX.
	if d.mode == SaveFile {
		dialog.ShowFileSave(func(writer fyne.URIWriteCloser, err error) {
			if err != nil || writer == nil {
				return
			}
			defer writer.Close()
			d.onSelected(d.currentFS, writer.URI().Path(), d.selectedFS)
			if d.pickerWin != nil {
				d.pickerWin.Close()
			}
		}, d.window)
		return
	}

	// Since Fyne has separate dialogs for files and folders, we let the user choose first.
	msg := "Choose what you want to open in local filesystem:"
	if d.mode == SaveFolder {
		msg = "Choose where to create the folder in local filesystem:"
	}

	content := container.NewVBox(
		widget.NewLabel(msg),
		container.NewHBox(
			layout.NewSpacer(),
			widget.NewButtonWithIcon("Select File", theme.FileIcon(), func() {
				dialog.ShowFileOpen(func(reader fyne.URIReadCloser, err error) {
					if err != nil || reader == nil {
						return
					}
					defer reader.Close()
					d.onSelected(d.currentFS, reader.URI().Path(), d.selectedFS)
					if d.pickerWin != nil {
						d.pickerWin.Close()
					}
				}, d.window)
			}),
			widget.NewButtonWithIcon("Select Folder", theme.FolderOpenIcon(), func() {
				dialog.ShowFolderOpen(func(l fyne.ListableURI, err error) {
					if err != nil || l == nil {
						return
					}
					d.onSelected(d.currentFS, l.Path(), d.selectedFS)
					if d.pickerWin != nil {
						d.pickerWin.Close()
					}
				}, d.window)
			}),
			layout.NewSpacer(),
		),
	)

	// In OpenFolder or SaveFolder mode, maybe we don't need the file button
	if d.mode == OpenFolder || d.mode == SaveFolder {
		content.Objects[1].(*fyne.Container).Objects[1].Hide() // Hide "Select File"
	}

	nativeChoice := dialog.NewCustom("Native Local Dialog", "Cancel", content, d.window)
	nativeChoice.Show()
}

func (d *OpenFileDialog) refresh() {
	d.fileTree.Refresh()
}

func (d *OpenFileDialog) Show() {
	d.pickerWin.Show()
}

// ShowOpenFileDialog is a helper function to create and show the dialog
func ShowOpenFileDialog(allFS map[string]fs.FS, initialID string, onSelected func(fsys fs.FS, path string, fsKey string), window fyne.Window) {
	d := NewFileDialog("Open File", OpenFile, allFS, onSelected, window, initialID)
	d.Show()
}

// ShowSaveFileDialog is a helper function to create and show the save dialog
func ShowSaveFileDialog(title string, isFolder bool, allFS map[string]fs.FS, onSelected func(fsys fs.FS, path string, fsKey string), window fyne.Window, initialID string) {
	mode := SaveFile
	if isFolder {
		mode = SaveFolder
	}
	d := NewFileDialog(title, mode, allFS, onSelected, window, initialID)
	d.Show()
}

// ShowFileDialog is a helper function to create and show a custom file dialog
func ShowFileDialog(title string, mode FileMode, allFS map[string]fs.FS, onSelected func(fsys fs.FS, path string, fsKey string), window fyne.Window, initialID string) {
	d := NewFileDialog(title, mode, allFS, onSelected, window, initialID)
	d.Show()
}
