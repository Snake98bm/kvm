package kvm

import (
	"errors"
	"testing"

	"github.com/jetkvm/kvm/internal/usbgadget"
)

// storageOff turns the USB mass storage device off in the config and leaves
// no gadget, so a mount that reached the gadget would panic.
func storageOff(t *testing.T) {
	t.Helper()
	previousConfig, previousGadget, previousState := config, gadget, currentVirtualMediaState
	t.Cleanup(func() {
		config, gadget, currentVirtualMediaState = previousConfig, previousGadget, previousState
	})
	config = &Config{UsbDevices: &usbgadget.Devices{Keyboard: true, AbsoluteMouse: true}}
	gadget = nil
	currentVirtualMediaState = nil
}

func TestMountsAreRefusedWhileMassStorageIsOff(t *testing.T) {
	storageOff(t)

	mounts := map[string]func() error{
		"url":                func() error { return prepareHTTPMount("http://192.0.2.1/image.iso", CDROM) },
		"storage file":       func() error { return prepareStorageMount("image.iso", CDROM) },
		"built-in image":     func() error { return rpcMountBuiltInImage("image.iso") },
		"image path":         func() error { return mountImage("/nonexistent/image.iso") },
		"built-in installer": prepareBuiltinInstallerMount,
		"mass storage mode":  func() error { _, err := rpcSetMassStorageMode("cdrom"); return err },
	}
	for name, mount := range mounts {
		if err := mount(); !errors.Is(err, ErrMassStorageOff) {
			t.Errorf("%s: error %v, want %v", name, err, ErrMassStorageOff)
		}
	}
	if currentVirtualMediaState != nil {
		t.Errorf("a refused mount left virtual media state %+v", currentVirtualMediaState)
	}
}

func TestStartupWithMassStorageOffRestoresNoMedia(t *testing.T) {
	storageOff(t)
	currentVirtualMediaState = &VirtualMediaState{Source: Storage, Mode: Disk, Filename: "image.iso"}

	if err := setInitialVirtualMediaState(); err != nil {
		t.Errorf("startup with mass storage off: %v", err)
	}
	if currentVirtualMediaState != nil {
		t.Errorf("startup with mass storage off set virtual media state %+v", currentVirtualMediaState)
	}
}

// An image mounted before storage was turned off can still be unmounted.
func TestUnmountWhileMassStorageIsOff(t *testing.T) {
	storageOff(t)
	currentVirtualMediaState = &VirtualMediaState{Source: Storage, Mode: Disk, Filename: "image.iso"}

	if err := unmountImageLocked(); err != nil {
		t.Errorf("unmount with mass storage off: %v", err)
	}
	if currentVirtualMediaState != nil {
		t.Errorf("unmount left virtual media state %+v", currentVirtualMediaState)
	}
}

func TestMountsAreNotRefusedWhileMassStorageIsOn(t *testing.T) {
	previousConfig := config
	t.Cleanup(func() { config = previousConfig })

	config = &Config{UsbDevices: &usbgadget.Devices{Keyboard: true, MassStorage: true}}
	if err := requireMassStorage(); err != nil {
		t.Errorf("mass storage on: %v", err)
	}
	config = &Config{}
	if err := requireMassStorage(); err != nil {
		t.Errorf("no USB device config: %v", err)
	}
}
