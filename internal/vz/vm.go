package vz

import (
	"fmt"
	"unsafe"
)

// VM states (mirror VZVirtualMachine.State)
const (
	StateStopped  = 0
	StateRunning  = 1
	StatePaused   = 2
	StateError    = 3
	StateStarting = 4
	StateStopping = 5
)

// VM represents a running virtual machine.
type VM struct {
	handle unsafe.Pointer
	kind   string // "linux" or "macos"
}

// linuxVMConfig is the relay VM. What it does not name it cannot ask for: the
// VM has the build link's NIC, then one on Virtualization.framework's NAT, a
// console and an entropy source, and no other device.
type linuxVMConfig struct {
	CPUs     int
	MemoryMB int
	// KernelPath and InitrdPath are the relay release's files, unchanged.
	KernelPath string
	InitrdPath string
	Cmdline    string
	// LinkFD is the relay's end of the build's socket pair.
	LinkFD int
	// ConsoleFD is where the VM's console is written.
	ConsoleFD int
}

type macOSVMConfig struct {
	CPUs               int
	MemoryMB           int
	DiskImagePath      string
	AuxStoragePath     string
	HardwareModelPath  string
	MachineIDPath      string
	SharedDirPath      string
	SharedDirTag       string
	FileHandleSocketFD int // -1 to skip
	AttachNAT          bool
}

// MacOSVMConfig is the exported form for external test harnesses.
type MacOSVMConfig = macOSVMConfig

// newLinuxVM creates the relay VM, which boots directly from a kernel and an
// initramfs.
func newLinuxVM(cfg linuxVMConfig) (*VM, error) {
	handle, err := createLinuxVM(cfg)
	if err != nil {
		return nil, err
	}
	return &VM{handle: handle, kind: "linux"}, nil
}

// NewMacOSVM creates a macOS VM (used for builds).
// Requires a restored disk image + platform state files from IPSW install.
func NewMacOSVM(cfg macOSVMConfig) (*VM, error) {
	handle, err := createMacOSVM(cfg)
	if err != nil {
		return nil, err
	}
	return &VM{handle: handle, kind: "macos"}, nil
}

// Start boots the virtual machine.
func (vm *VM) Start() error {
	if vm.handle == nil {
		return fmt.Errorf("VM not initialized")
	}
	return startVM(vm.handle)
}

// Stop gracefully shuts down the virtual machine.
func (vm *VM) Stop() error {
	if vm.handle == nil {
		return nil
	}
	state := vmState(vm.handle)
	if state == StateStopped || state == StateError {
		return nil
	}
	return stopVM(vm.handle)
}

// Wait returns once the VM, which must have started, has stopped: nil when its
// guest powered it off or Stop stopped it, else why
// Virtualization.framework did.
func (vm *VM) Wait() error {
	if vm.handle == nil {
		return nil
	}
	return waitVM(vm.handle)
}

// State returns the current VM state.
func (vm *VM) State() int {
	if vm.handle == nil {
		return StateStopped
	}
	return vmState(vm.handle)
}

// IsRunning returns true if the VM is in the running state.
func (vm *VM) IsRunning() bool {
	return vm.State() == StateRunning
}
