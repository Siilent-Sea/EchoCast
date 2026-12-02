//go:build linux && desktop

package desktop

import (
	"context"
	"fmt"
	"os"
	"sync/atomic"

	"github.com/godbus/dbus/v5"
)

const itemPath = dbus.ObjectPath("/StatusNotifierItem")
const menuPath = dbus.ObjectPath("/MenuBar")
const itemInterface = "org.kde.StatusNotifierItem"
const menuInterface = "com.canonical.dbusmenu"

type linuxTray struct {
	actions  Actions
	count    atomic.Int32
	revision atomic.Uint32
}

func supported(string) bool { return os.Getenv("DBUS_SESSION_BUS_ADDRESS") != "" }
func runTray(ctx context.Context, _ string, count func() int, notices <-chan string, actions Actions, ready func()) {
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		return
	}
	defer conn.Close()
	tray := &linuxTray{actions: actions}
	if conn.Export(tray, itemPath, itemInterface) != nil || conn.Export(tray, itemPath, "org.freedesktop.DBus.Properties") != nil || conn.Export(tray, menuPath, menuInterface) != nil {
		return
	}
	watcher := conn.Object("org.kde.StatusNotifierWatcher", "/StatusNotifierWatcher")
	if err = watcher.CallWithContext(ctx, "org.kde.StatusNotifierWatcher.RegisterStatusNotifierItem", 0, string(itemPath)).Err; err != nil {
		return
	}
	ready()
	updateStatus(ctx, count, notices, func(s Status) error {
		if old := tray.count.Swap(int32(s.Count)); old != int32(s.Count) {
			conn.Emit(menuPath, menuInterface+".LayoutUpdated", tray.revision.Add(1), int32(0))
			conn.Emit(itemPath, itemInterface+".NewTitle")
		}
		if s.Notice != "" {
			notify := conn.Object("org.freedesktop.Notifications", "/org/freedesktop/Notifications")
			notify.CallWithContext(ctx, "org.freedesktop.Notifications.Notify", 0, "EchoCast", uint32(0), "media-playback-start", "EchoCast", s.Notice, []string{}, map[string]dbus.Variant{}, int32(4000))
		}
		return nil
	})
}
func (t *linuxTray) GetAll(_ string) (map[string]dbus.Variant, *dbus.Error) {
	return map[string]dbus.Variant{"Category": dbus.MakeVariant("ApplicationStatus"), "Id": dbus.MakeVariant("echocast"),
		"Title": dbus.MakeVariant(fmt.Sprintf("EchoCast (%d)", t.count.Load())), "Status": dbus.MakeVariant("Active"),
		"IconName": dbus.MakeVariant("media-playback-start"), "Menu": dbus.MakeVariant(menuPath), "ItemIsMenu": dbus.MakeVariant(false),
		"WindowId": dbus.MakeVariant(int32(0))}, nil
}
func (t *linuxTray) Get(iface, key string) (dbus.Variant, *dbus.Error) {
	all, _ := t.GetAll(iface)
	if v, ok := all[key]; ok {
		return v, nil
	}
	return dbus.MakeVariant(""), dbus.NewError("org.freedesktop.DBus.Error.UnknownProperty", []any{key})
}
func (t *linuxTray) Activate(_, _ int32) *dbus.Error { commandAction(t.actions, "open"); return nil }
func (t *linuxTray) SecondaryActivate(_, _ int32) *dbus.Error {
	commandAction(t.actions, "open")
	return nil
}
func (t *linuxTray) ContextMenu(_, _ int32) *dbus.Error   { return nil }
func (t *linuxTray) Scroll(_ int32, _ string) *dbus.Error { return nil }

type menuNode struct {
	ID         int32
	Properties map[string]dbus.Variant
	Children   []dbus.Variant
}

func (t *linuxTray) menu() []menuNode {
	labels := []string{"Open Web Console", fmt.Sprintf("Active recordings: %d", t.count.Load()), "Open Recording Folder", "Safe Stop & Quit"}
	out := []menuNode{}
	for i, label := range labels {
		out = append(out, menuNode{int32(i + 1), map[string]dbus.Variant{"label": dbus.MakeVariant(label), "enabled": dbus.MakeVariant(i != 1), "visible": dbus.MakeVariant(true)}, []dbus.Variant{}})
	}
	return out
}
func (t *linuxTray) GetLayout(parent, _ int32, _ []string) (uint32, menuNode, *dbus.Error) {
	root := menuNode{ID: parent, Properties: map[string]dbus.Variant{"children-display": dbus.MakeVariant("submenu")}, Children: []dbus.Variant{}}
	for _, v := range t.menu() {
		if parent == 0 {
			root.Children = append(root.Children, dbus.MakeVariant(v))
		} else if parent == v.ID {
			return t.revision.Load(), v, nil
		}
	}
	return t.revision.Load(), root, nil
}

type menuProps struct {
	ID         int32
	Properties map[string]dbus.Variant
}

func (t *linuxTray) GetGroupProperties(ids []int32, _ []string) ([]menuProps, *dbus.Error) {
	result := []menuProps{}
	for _, entry := range t.menu() {
		for _, id := range ids {
			if entry.ID == id {
				result = append(result, menuProps{id, entry.Properties})
				break
			}
		}
	}
	return result, nil
}
func (t *linuxTray) AboutToShow(_ int32) (bool, *dbus.Error) { return false, nil }
func (t *linuxTray) Event(id int32, event string, _ dbus.Variant, _ uint32) *dbus.Error {
	if event == "clicked" {
		switch id {
		case 1:
			commandAction(t.actions, "open")
		case 3:
			commandAction(t.actions, "folder")
		case 4:
			commandAction(t.actions, "quit")
		}
	}
	return nil
}
