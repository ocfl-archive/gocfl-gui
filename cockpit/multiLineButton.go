package cockpit

import (
	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/widget"
)

// multiLineButton ist ein benutzerdefiniertes Widget, das mehrzeiligen Text in einem Button ermöglicht
type multiLineButton struct {
	widget.BaseWidget
	Icon     fyne.Resource
	Text     string
	OnTapped func()

	label *widget.Label
	icon  *widget.Icon
}

func newMultiLineButton(text string, icon fyne.Resource, tapped func()) *multiLineButton {
	b := &multiLineButton{
		Text:     text,
		Icon:     icon,
		OnTapped: tapped,
	}
	b.ExtendBaseWidget(b)
	return b
}

func (b *multiLineButton) Refresh() {
	b.BaseWidget.Refresh()
}

func (b *multiLineButton) CreateRenderer() fyne.WidgetRenderer {
	b.label = widget.NewLabel(b.Text)
	b.label.Alignment = fyne.TextAlignCenter
	b.label.Wrapping = fyne.TextWrapWord

	b.icon = widget.NewIcon(b.Icon)

	// Wir nutzen ein VBox-Layout, um Icon oben (aber dominant) und Text unten zu haben.
	// Damit das Icon dominant ist, packen wir es in einen Container, der es zentriert.
	iconContainer := container.NewCenter(b.icon)
	content := container.NewBorder(nil, b.label, nil, nil, iconContainer)

	return &multiLineButtonRenderer{
		button:  b,
		content: content,
	}
}

func (b *multiLineButton) Tapped(_ *fyne.PointEvent) {
	if b.OnTapped != nil {
		b.OnTapped()
	}
}

type multiLineButtonRenderer struct {
	button  *multiLineButton
	content fyne.CanvasObject
}

func (r *multiLineButtonRenderer) Destroy() {}

func (r *multiLineButtonRenderer) Layout(size fyne.Size) {
	// Das Icon soll dominant sein. Wir geben ihm ca. 60-70% der Höhe.
	r.content.Resize(size)

	// Wir forcieren eine Mindestgröße für das Icon, damit es nicht winzig bleibt.
	// In Fyne ist das Icon-Widget oft durch das Theme begrenzt, aber im Center-Container
	// und mit manueller Größenanpassung können wir mehr erreichen.
	iconWidth := size.Width * 0.8
	iconHeight := size.Height * 0.6
	r.button.icon.Resize(fyne.NewSize(iconWidth, iconHeight))

	// Manuelle Zentrierung des Icons innerhalb der Breite
	// Da das Icon in einem Center-Container (iconContainer) liegt, der wiederum
	// das Center des Border-Layouts (content) ist, sollte Resize des Icons
	// und anschliessendes Move() helfen, falls der Center-Container es nicht automatisch tut.
	// Aber im Center-Container sollte Move relativ zum Container sein.
	r.button.icon.Move(fyne.NewPos((size.Width-iconWidth)/2, (size.Height*0.7-iconHeight)/2))
}

func (r *multiLineButtonRenderer) MinSize() fyne.Size {
	ms := r.content.MinSize()
	// Wir stellen sicher, dass der Button genug Platz für ein großes Icon bietet
	return fyne.NewSize(fyne.Max(ms.Width, 40), fyne.Max(ms.Height, 60))
}

func (r *multiLineButtonRenderer) Objects() []fyne.CanvasObject {
	return []fyne.CanvasObject{r.content}
}

func (r *multiLineButtonRenderer) Refresh() {
	r.button.label.SetText(r.button.Text)
	r.button.icon.SetResource(r.button.Icon)
	r.content.Refresh()
}
