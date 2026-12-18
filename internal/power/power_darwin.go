//go:build darwin && cgo

package power

/*
#cgo LDFLAGS: -framework CoreFoundation -framework IOKit
#include <IOKit/ps/IOPowerSources.h>
#include <IOKit/pwr_mgt/IOPMLib.h>

extern void kaguyaPowerChanged(void);

static void powerChanged(void *context) {
	kaguyaPowerChanged();
}

static CFRunLoopSourceRef observePower(void) {
	CFRunLoopSourceRef source = IOPSNotificationCreateRunLoopSource(powerChanged, NULL);
	if (source) CFRunLoopAddSource(CFRunLoopGetMain(), source, kCFRunLoopCommonModes);
	return source;
}

static int externalPower(void) {
	CFTypeRef snapshot = IOPSCopyPowerSourcesInfo();
	if (!snapshot) return -1;
	CFStringRef type = IOPSGetProvidingPowerSourceType(snapshot);
	int ac = type ? CFEqual(type, CFSTR(kIOPMACPowerKey)) : -1;
	CFRelease(snapshot);
	return ac;
}

static IOReturn preventIdleSleep(IOPMAssertionID *id) {
	return IOPMAssertionCreateWithName(kIOPMAssertionTypePreventUserIdleSystemSleep,
		kIOPMAssertionLevelOn, CFSTR("Kaguya: keep computer awake"), id);
}

static bool assertionValid(IOPMAssertionID id) {
	CFDictionaryRef props = IOPMAssertionCopyProperties(id);
	if (!props) return false;
	CFRelease(props);
	return true;
}
*/
import "C"

import (
	"errors"
	"fmt"

	"go.uber.org/zap"
)

const Supported = true

type macDriver struct {
	source C.CFRunLoopSourceRef
	id     C.IOPMAssertionID
}

// Start 在 Wails 主事件循环启动后、接收首个任务之前调用一次。
func Start(log *zap.Logger, mode string, onBattery bool) {
	d := &macDriver{source: C.observePower()}
	if d.source == 0 {
		log.Warn("cannot monitor macOS power source; AC-only wake disabled")
	}
	Desktop.mu.Lock()
	defer Desktop.mu.Unlock()
	Desktop.driver, Desktop.log = d, log
	Desktop.mode, Desktop.onBattery = mode, onBattery
	Desktop.reconcile()
}

//export kaguyaPowerChanged
func kaguyaPowerChanged() {
	Desktop.Refresh(false)
}

func (d *macDriver) externalPower() (bool, error) {
	if d.source == 0 {
		return false, errors.New("power source monitor unavailable")
	}
	ac := C.externalPower()
	if ac < 0 {
		return false, errors.New("unknown power source")
	}
	return ac == 1, nil
}

func (d *macDriver) acquire() error {
	if rc := C.preventIdleSleep(&d.id); rc != 0 {
		return fmt.Errorf("IOPMAssertionCreateWithName: %#x", uint32(rc))
	}
	return nil
}

func (d *macDriver) release() error {
	if rc := C.IOPMAssertionRelease(d.id); rc != 0 {
		return fmt.Errorf("IOPMAssertionRelease: %#x", uint32(rc))
	}
	return nil
}

func (d *macDriver) valid() bool { return bool(C.assertionValid(d.id)) }

func (d *macDriver) close() {
	if d.source != 0 {
		C.CFRunLoopSourceInvalidate(d.source)
		C.CFRelease(C.CFTypeRef(d.source))
	}
}
