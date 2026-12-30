package server

import "ur-backupos/internal/storageprov"

// browserPoolChoose is the choice of the disks for a new pool, the template
// "pool-choose". It only observes and plans.
type browserPoolChoose struct {
	Disks         []browserPoolDisk
	Required      int
	OldDisks      bool // disks of an earlier pool, while none is open
	Error, Detail string
}

type browserPoolDisk struct {
	Serial, Name, Size, Status, StatusKey string
	Selectable                            bool
	Checked                               bool
}

func poolChoose(v browserView, devices []storageprov.Device, chosen []string) *browserPoolChoose {
	out := &browserPoolChoose{Required: poolSlots}
	for _, d := range devices {
		if d.Type != "disk" {
			continue
		}
		disk := browserPoolDisk{Serial: d.Serial, Name: d.Name, Size: v.size(float64(d.Size))}
		switch {
		case d.Serial == "" || !serialAllowed(d.Serial):
			disk.StatusKey, disk.Status = "unusable", v.Text("Keine verwendbare Seriennummer")
		case d.ReadOnly || d.Removable:
			disk.StatusKey, disk.Status = "unusable", v.Text("Schreibgeschützt oder Wechseldatenträger")
		case diskInUse(d):
			disk.StatusKey, disk.Status = "busy", v.Text("In Benutzung (eingehängt oder geöffnet)")
		case len(d.Children) == 0 && d.FSType == "" && d.PTType == "":
			disk.StatusKey, disk.Status, disk.Selectable = "free", v.Text("Frei"), true
		case d.FSType == "crypto_LUKS" && len(d.Children) == 0:
			disk.StatusKey, disk.Status = "old", v.Text("Enthält verschlüsselte Daten, etwa von einem alten Pool (wird nie überschrieben)")
			out.OldDisks = true
		default:
			disk.StatusKey, disk.Status = "signature", v.Text("Enthält Partitionen oder Dateisystem (wird nie überschrieben)")
		}
		disk.Checked = disk.Selectable && contains(chosen, d.Serial)
		out.Disks = append(out.Disks, disk)
	}
	return out
}
