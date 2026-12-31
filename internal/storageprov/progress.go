package storageprov

// Steps of Create and Reset, in this order. Reset alone stops the service and
// releases the disks first.
const (
	StepCheck   = "check"
	StepStop    = "stop"
	StepRelease = "release"
	StepDisks   = "disks"
	StepBoot    = "boot"
	StepService = "service"
	StepBundle  = "bundle"
	StepReady   = "ready"
)

// Progress is called when a step begins; done and total count disks and are
// zero for every other step.
type Progress func(step string, done, total int)

func (p Progress) tell(step string, done, total int) {
	if p != nil {
		p(step, done, total)
	}
}
