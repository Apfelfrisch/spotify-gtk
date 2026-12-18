package ui

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"

	"codeberg.org/puregotk/puregotk/v4/gtk"

	"github.com/nils/spotify/internal/backend"
)

// devicePanel is the Spotify Connect picker. A button in the player bar opens
// a popover with the device that plays, its volume, and the account's other
// devices; picking one moves the playback there. A strip under the player bar
// names the device while it is not this one.
type devicePanel struct {
	app *App

	button     *gtk.MenuButton
	popover    *gtk.Popover
	strip      *gtk.Button
	stripLabel *gtk.Label

	card      *gtk.Box
	cardName  *gtk.Label
	cardTrack *gtk.Label
	cardIcon  *gtk.Image
	volume    *gtk.Scale

	list    *gtk.ListBox
	empty   *gtk.Label
	targets []backend.Device
}

func newDevicePanel(a *App) *devicePanel {
	d := &devicePanel{app: a}

	d.cardName = label("", "title-2")
	d.cardTrack = label("", "caption", "connect-track")
	text := vbox(4, &d.cardName.Widget, &d.cardTrack.Widget)
	text.SetHexpand(true)
	d.cardIcon = gtk.NewImageFromIconName("computer-symbolic")
	d.cardIcon.SetPixelSize(32)
	d.cardIcon.AddCssClass("accent")
	head := hbox(12, &text.Widget, &d.cardIcon.Widget)

	d.volume = newVolumeScale(a)
	d.volume.SetHexpand(true)
	low := gtk.NewImageFromIconName("audio-volume-low-symbolic")
	high := gtk.NewImageFromIconName("audio-volume-high-symbolic")
	volume := hbox(6, &low.Widget, &d.volume.Widget, &high.Widget)

	d.card = vbox(12, &head.Widget, &volume.Widget)
	d.card.AddCssClass("card")
	d.card.AddCssClass("connect-card")

	d.list = gtk.NewListBox()
	d.list.SetSelectionMode(gtk.SelectionNoneValue)
	d.list.AddCssClass("navigation-sidebar")
	d.list.AddCssClass("connect-list")
	onRowActivated(d.list, d.pick)
	d.empty = wrapLabel("No other devices are online. Spotify on your phone, another computer or a speaker shows up here.", "dim-label", "connect-empty")

	heading := label("Connect", "title-2")
	content := vbox(12, &heading.Widget, &d.card.Widget, &d.list.Widget, &d.empty.Widget)
	content.AddCssClass("connect-panel")
	content.SetSizeRequest(360, -1)

	var popover *gtk.Popover
	d.button, popover = popoverButton("sg-devices-symbolic", "Connect to a device", &content.Widget)
	d.button.SetDirection(gtk.ArrowUpValue)
	d.button.AddCssClass("flat")
	d.button.AddCssClass("circular")
	onShow(&popover.Widget, a.refreshDevices)

	icon := gtk.NewImageFromIconName("sg-devices-symbolic")
	d.stripLabel = label("")
	d.strip = gtk.NewButton()
	stripContent := hbox(8, &icon.Widget, &d.stripLabel.Widget)
	stripContent.SetHalign(gtk.AlignEndValue)
	d.strip.SetChild(&stripContent.Widget)
	stripContent.Unref()
	d.strip.AddCssClass("connect-strip")
	d.strip.SetVisible(false)
	onClicked(d.strip, d.button.Popup)

	d.update(&backend.Devices{})
	return d
}

func (d *devicePanel) update(devs *backend.Devices) {
	remote := devs.Remote()
	d.strip.SetVisible(remote != nil)
	setToggled(&d.button.Widget, remote != nil)
	if remote != nil {
		d.stripLabel.SetText("Playing on " + remote.Name)
		d.button.SetTooltipText("Playing on " + remote.Name)
	} else {
		d.button.SetTooltipText("Connect to a device")
	}
	d.renderCard(devs.Active(), devs.NowPlaying)
	d.renderList(devs.List)
}

// renderCard shows the device that plays; its volume is the bar's, kept in
// step by setVolume.
func (d *devicePanel) renderCard(active *backend.Device, np *backend.NowPlaying) {
	d.card.SetVisible(active != nil)
	if active == nil {
		return
	}
	d.cardName.SetText(active.Name)
	d.cardIcon.SetFromIconName(deviceIcon(active.Type))

	d.cardTrack.SetVisible(np != nil && np.Name != "")
	if np != nil {
		text := np.Name
		if np.Artist != "" {
			text += " — " + np.Artist
		}
		d.cardTrack.SetText(text)
		setToggled(&d.cardTrack.Widget, np.Playing)
	}
}

func (d *devicePanel) setVolume(pct float64) { d.volume.SetValue(pct) }

// renderList lists the devices playback can move to: this one first, then
// the others by name. Cluster updates come with every play, pause or seek
// anywhere, so the rows are only rebuilt when the devices changed.
func (d *devicePanel) renderList(devices []backend.Device) {
	var targets []backend.Device
	for _, dev := range devices {
		if !dev.Active {
			targets = append(targets, dev)
		}
	}
	slices.SortFunc(targets, func(x, y backend.Device) int {
		if x.Self != y.Self {
			if x.Self {
				return -1
			}
			return 1
		}
		return cmp.Compare(strings.ToLower(x.Name), strings.ToLower(y.Name))
	})
	if !slices.Equal(targets, d.targets) {
		d.targets = targets
		d.list.RemoveAll()
		for _, dev := range targets {
			name := dev.Name
			if dev.Self {
				name = "This computer"
			}
			icon := gtk.NewImageFromIconName(deviceIcon(dev.Type))
			icon.SetPixelSize(24)
			title := label(name)
			row := addRow(d.list, &hbox(16, &icon.Widget, &title.Widget).Widget)
			row.SetActivatable(dev.CanTransfer)
			row.SetSensitive(dev.CanTransfer)
		}
	}
	d.list.SetVisible(len(d.targets) > 0)
	d.empty.SetVisible(len(d.targets) == 0)
}

func (d *devicePanel) pick(idx int) {
	if idx < 0 || idx >= len(d.targets) {
		return
	}
	a := d.app
	dev := d.targets[idx]
	d.list.SetSensitive(false)
	a.do("transfer", func(ctx context.Context) error {
		err := a.be.Transfer(ctx, dev.ID)
		runOnMain(func() { d.list.SetSensitive(true) })
		if err != nil {
			return fmt.Errorf("could not switch to %s: %w", dev.Name, err)
		}
		return nil
	})
}

func deviceIcon(kind string) string {
	switch kind {
	case "smartphone":
		return "phone-symbolic"
	case "tablet":
		return "tablet-symbolic"
	case "computer", "chromebook":
		return "computer-symbolic"
	case "tv", "stb", "cast_video":
		return "video-display-symbolic"
	case "game_console":
		return "input-gaming-symbolic"
	default:
		return "audio-speakers-symbolic"
	}
}
