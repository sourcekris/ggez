//go:build windows

package hid

import (
	"fmt"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Load Windows system DLLs exclusively from %SystemRoot%\System32 to prevent
// DLL search-order hijacking.
var (
	modSetupAPI = windows.NewLazySystemDLL("setupapi.dll")
	modHID      = windows.NewLazySystemDLL("hid.dll")

	procSetupDiGetClassDevsW            = modSetupAPI.NewProc("SetupDiGetClassDevsW")
	procSetupDiEnumDeviceInterfaces     = modSetupAPI.NewProc("SetupDiEnumDeviceInterfaces")
	procSetupDiGetDeviceInterfaceDetail = modSetupAPI.NewProc("SetupDiGetDeviceInterfaceDetailW")
	procSetupDiDestroyDeviceInfoList    = modSetupAPI.NewProc("SetupDiDestroyDeviceInfoList")

	procHidDGetHidGuid            = modHID.NewProc("HidD_GetHidGuid")
	procHidDGetAttributes         = modHID.NewProc("HidD_GetAttributes")
	procHidDGetPreparsedData      = modHID.NewProc("HidD_GetPreparsedData")
	procHidDFreePreparsedData     = modHID.NewProc("HidD_FreePreparsedData")
	procHidPGetCaps               = modHID.NewProc("HidP_GetCaps")
	procHidDGetManufacturerString = modHID.NewProc("HidD_GetManufacturerString")
	procHidDGetProductString      = modHID.NewProc("HidD_GetProductString")
	procHidDGetSerialNumberString = modHID.NewProc("HidD_GetSerialNumberString")
	procHidDSetFeature            = modHID.NewProc("HidD_SetFeature")
	procHidDGetFeature            = modHID.NewProc("HidD_GetFeature")
	procHidDGetInputReport        = modHID.NewProc("HidD_GetInputReport")
	procHidDFlushQueue            = modHID.NewProc("HidD_FlushQueue")
)

const (
	digcfPresent         = 0x00000002
	digcfDeviceInterface = 0x00000010
	hidpStatusSuccess    = 0x00110000
	errorNoMoreItems     = windows.Errno(259)
)

type spDeviceInterfaceData struct {
	cbSize             uint32
	interfaceClassGuid windows.GUID
	flags              uint32
	reserved           uintptr
}

type hiddAttributes struct {
	size          uint32
	vendorID      uint16
	productID     uint16
	versionNumber uint16
}

type hidpCaps struct {
	Usage                     uint16
	UsagePage                 uint16
	InputReportByteLength     uint16
	OutputReportByteLength    uint16
	FeatureReportByteLength   uint16
	Reserved                  [17]uint16
	NumberLinkCollectionNodes uint16
	NumberInputButtonCaps     uint16
	NumberInputValueCaps      uint16
	NumberInputDataIndices    uint16
	NumberOutputButtonCaps    uint16
	NumberOutputValueCaps     uint16
	NumberOutputDataIndices   uint16
	NumberFeatureButtonCaps   uint16
	NumberFeatureValueCaps    uint16
	NumberFeatureDataIndices  uint16
}

// Enumerate returns all present HID collections matching vid and pid.
// Passing 0 for vid or pid acts as a wildcard.
func Enumerate(vid, pid uint16) ([]DeviceInfo, error) {
	var hidGUID windows.GUID
	procHidDGetHidGuid.Call(uintptr(unsafe.Pointer(&hidGUID)))

	devInfo, _, err := procSetupDiGetClassDevsW.Call(
		uintptr(unsafe.Pointer(&hidGUID)),
		0,
		0,
		digcfPresent|digcfDeviceInterface,
	)
	if devInfo == uintptr(windows.InvalidHandle) {
		return nil, fmt.Errorf("SetupDiGetClassDevsW: %w", err)
	}
	defer procSetupDiDestroyDeviceInfoList.Call(devInfo)

	// SP_DEVICE_INTERFACE_DETAIL_DATA_W.cbSize is 8 on 64-bit Windows, 6 on 32-bit.
	detailCbSize := uint32(6)
	if unsafe.Sizeof(uintptr(0)) == 8 {
		detailCbSize = 8
	}

	var results []DeviceInfo
	for idx := uint32(0); ; idx++ {
		ifData := spDeviceInterfaceData{
			cbSize: uint32(unsafe.Sizeof(spDeviceInterfaceData{})),
		}
		ok, _, callErr := procSetupDiEnumDeviceInterfaces.Call(
			devInfo,
			0,
			uintptr(unsafe.Pointer(&hidGUID)),
			uintptr(idx),
			uintptr(unsafe.Pointer(&ifData)),
		)
		if ok == 0 {
			if callErr == errorNoMoreItems {
				break
			}
			return results, fmt.Errorf("SetupDiEnumDeviceInterfaces(%d): %w", idx, callErr)
		}

		var reqSize uint32
		procSetupDiGetDeviceInterfaceDetail.Call(
			devInfo,
			uintptr(unsafe.Pointer(&ifData)),
			0,
			0,
			uintptr(unsafe.Pointer(&reqSize)),
			0,
		)
		if reqSize <= 4 {
			continue
		}

		buf := make([]byte, reqSize)
		*(*uint32)(unsafe.Pointer(&buf[0])) = detailCbSize

		ok, _, _ = procSetupDiGetDeviceInterfaceDetail.Call(
			devInfo,
			uintptr(unsafe.Pointer(&ifData)),
			uintptr(unsafe.Pointer(&buf[0])),
			uintptr(reqSize),
			0,
			0,
		)
		if ok == 0 {
			continue
		}

		path := windows.UTF16PtrToString((*uint16)(unsafe.Pointer(&buf[4])))
		info, okQuery := queryDeviceInfo(path, vid, pid)
		if okQuery {
			results = append(results, info)
		}
	}

	return results, nil
}

func queryDeviceInfo(path string, wantVID, wantPID uint16) (DeviceInfo, bool) {
	pathPtr, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return DeviceInfo{}, false
	}

	// DesiredAccess=0 opens a metadata-only handle that works even on exclusively
	// held system keyboard/mouse collections.
	h, err := windows.CreateFile(
		pathPtr,
		0,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE,
		nil,
		windows.OPEN_EXISTING,
		0,
		0,
	)
	if err != nil {
		return DeviceInfo{}, false
	}
	defer windows.CloseHandle(h)

	attrs := hiddAttributes{
		size: uint32(unsafe.Sizeof(hiddAttributes{})),
	}
	ok, _, _ := procHidDGetAttributes.Call(uintptr(h), uintptr(unsafe.Pointer(&attrs)))
	if ok == 0 {
		return DeviceInfo{}, false
	}
	if wantVID != 0 && attrs.vendorID != wantVID {
		return DeviceInfo{}, false
	}
	if wantPID != 0 && attrs.productID != wantPID {
		return DeviceInfo{}, false
	}

	var ppd uintptr
	ok, _, _ = procHidDGetPreparsedData.Call(uintptr(h), uintptr(unsafe.Pointer(&ppd)))
	if ok == 0 {
		return DeviceInfo{}, false
	}
	defer procHidDFreePreparsedData.Call(ppd)

	var caps hidpCaps
	status, _, _ := procHidPGetCaps.Call(ppd, uintptr(unsafe.Pointer(&caps)))
	if uint32(status) != hidpStatusSuccess {
		return DeviceInfo{}, false
	}

	return DeviceInfo{
		Path:             path,
		VendorID:         attrs.vendorID,
		ProductID:        attrs.productID,
		VersionNumber:    attrs.versionNumber,
		UsagePage:        caps.UsagePage,
		Usage:            caps.Usage,
		InputReportLen:   caps.InputReportByteLength,
		OutputReportLen:  caps.OutputReportByteLength,
		FeatureReportLen: caps.FeatureReportByteLength,
		Manufacturer:     readHIDString(procHidDGetManufacturerString, h),
		Product:          readHIDString(procHidDGetProductString, h),
		Serial:           readHIDString(procHidDGetSerialNumberString, h),
	}, true
}

func readHIDString(proc *windows.LazyProc, h windows.Handle) string {
	var buf [256]uint16
	ok, _, _ := proc.Call(
		uintptr(h),
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(len(buf)*2),
	)
	if ok == 0 {
		return ""
	}
	return windows.UTF16ToString(buf[:])
}

// Device is an open native Windows HID collection handle.
//
// It keeps a synchronous handle for HidD_SetFeature/HidD_GetFeature (which
// internally issue synchronous DeviceIoControl calls) and a separate overlapped
// handle for ReadFile/WriteFile so interrupt I/O supports clean timeouts.
type Device struct {
	mu         sync.Mutex
	info       DeviceInfo
	ioHandle   windows.Handle
	featHandle windows.Handle
	readEvent  windows.Handle
	writeEvent windows.Handle
	closed     bool
}

// OpenMatching finds and opens the first attached HID collection matching the
// given VID, PID, UsagePage, and Usage.
func OpenMatching(vid, pid, usagePage, usage uint16) (*Device, error) {
	devs, err := Enumerate(vid, pid)
	if err != nil {
		return nil, err
	}
	for _, d := range devs {
		if d.UsagePage == usagePage && d.Usage == usage {
			return Open(d)
		}
	}
	return nil, fmt.Errorf("%w: VID=0x%04X PID=0x%04X UsagePage=0x%04X Usage=0x%04X",
		ErrNotFound, vid, pid, usagePage, usage)
}

// OpenMatchingReadOnly finds and opens an input-only HID collection (such as
// UsagePage 0xFFC1) with GENERIC_READ only so Windows does not reject collections
// that declare zero Output/Feature reports.
func OpenMatchingReadOnly(vid, pid, usagePage, usage uint16) (*Device, error) {
	devs, err := Enumerate(vid, pid)
	if err != nil {
		return nil, err
	}
	for _, d := range devs {
		if d.UsagePage == usagePage && d.Usage == usage {
			return OpenReadOnly(d)
		}
	}
	return nil, fmt.Errorf("%w: VID=0x%04X PID=0x%04X UsagePage=0x%04X Usage=0x%04X",
		ErrNotFound, vid, pid, usagePage, usage)
}

// OpenReadOnly opens an HID collection strictly for overlapped Input reads.
func OpenReadOnly(info DeviceInfo) (*Device, error) {
	pathPtr, err := windows.UTF16PtrFromString(info.Path)
	if err != nil {
		return nil, err
	}

	const share = windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE
	ioHandle, err := windows.CreateFile(
		pathPtr, windows.GENERIC_READ, share, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OVERLAPPED, 0,
	)
	if err != nil {
		return nil, fmt.Errorf("open read-only HID handle: %w", err)
	}

	readEvent, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		windows.CloseHandle(ioHandle)
		return nil, fmt.Errorf("create read event: %w", err)
	}

	return &Device{
		info:       info,
		ioHandle:   ioHandle,
		featHandle: windows.InvalidHandle,
		readEvent:  readEvent,
	}, nil
}

// OpenFeatureOnly opens an HID collection solely for HidD_SetFeature and
// HidD_GetFeature calls. It tries GENERIC_READ|GENERIC_WRITE first and falls
// back to DesiredAccess=0, which Windows permits for Feature report IOCTLs
// even on mouse/keyboard collections exclusively held by the OS input driver.
func OpenFeatureOnly(info DeviceInfo) (*Device, error) {
	pathPtr, err := windows.UTF16PtrFromString(info.Path)
	if err != nil {
		return nil, err
	}

	const share = windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE
	featHandle, err := windows.CreateFile(
		pathPtr, windows.GENERIC_READ|windows.GENERIC_WRITE, share, nil, windows.OPEN_EXISTING, 0, 0,
	)
	if err != nil {
		featHandle, err = windows.CreateFile(
			pathPtr, 0, share, nil, windows.OPEN_EXISTING, 0, 0,
		)
	}
	if err != nil {
		return nil, fmt.Errorf("open feature-only HID handle: %w", err)
	}

	return &Device{
		info:       info,
		ioHandle:   windows.InvalidHandle,
		featHandle: featHandle,
	}, nil
}

// Open opens an enumerated HID collection for read/write and feature reports.
func Open(info DeviceInfo) (*Device, error) {
	pathPtr, err := windows.UTF16PtrFromString(info.Path)
	if err != nil {
		return nil, err
	}

	const access = windows.GENERIC_READ | windows.GENERIC_WRITE
	const share = windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE

	ioHandle, err := windows.CreateFile(
		pathPtr, access, share, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OVERLAPPED, 0,
	)
	if err != nil {
		return nil, fmt.Errorf("open overlapped HID handle: %w", err)
	}

	featHandle, err := windows.CreateFile(
		pathPtr, access, share, nil, windows.OPEN_EXISTING, 0, 0,
	)
	if err != nil {
		windows.CloseHandle(ioHandle)
		return nil, fmt.Errorf("open feature HID handle: %w", err)
	}

	readEvent, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		windows.CloseHandle(featHandle)
		windows.CloseHandle(ioHandle)
		return nil, fmt.Errorf("create read event: %w", err)
	}

	writeEvent, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		windows.CloseHandle(readEvent)
		windows.CloseHandle(featHandle)
		windows.CloseHandle(ioHandle)
		return nil, fmt.Errorf("create write event: %w", err)
	}

	return &Device{
		info:       info,
		ioHandle:   ioHandle,
		featHandle: featHandle,
		readEvent:  readEvent,
		writeEvent: writeEvent,
	}, nil
}

// Info returns the device metadata and report byte lengths.
func (d *Device) Info() DeviceInfo {
	return d.info
}

// FlushInput drops any queued unread input reports from the OS ring buffer.
func (d *Device) FlushInput() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed || d.ioHandle == windows.InvalidHandle {
		return windows.ERROR_INVALID_HANDLE
	}
	ok, _, err := procHidDFlushQueue.Call(uintptr(d.ioHandle))
	if ok == 0 {
		return fmt.Errorf("HidD_FlushQueue: %w", err)
	}
	return nil
}

// WriteOutput sends a single HID Output report (including leading Report ID byte).
func (d *Device) WriteOutput(report []byte, timeout time.Duration) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed || d.writeEvent == 0 {
		return windows.ERROR_INVALID_HANDLE
	}
	if len(report) != int(d.info.OutputReportLen) {
		return fmt.Errorf("hid: output report length %d, want %d", len(report), d.info.OutputReportLen)
	}
	if err := windows.ResetEvent(d.writeEvent); err != nil {
		return fmt.Errorf("ResetEvent: %w", err)
	}

	ov := windows.Overlapped{HEvent: d.writeEvent}
	var written uint32
	err := windows.WriteFile(d.ioHandle, report, &written, &ov)
	if err == nil {
		return nil
	}
	if err != windows.ERROR_IO_PENDING {
		return fmt.Errorf("WriteFile: %w", err)
	}

	return waitOverlapped(d.ioHandle, &ov, d.writeEvent, timeout, &written)
}

// ReadInput reads a single HID Input report (including leading Report ID byte).
func (d *Device) ReadInput(buf []byte, timeout time.Duration) (int, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed || d.ioHandle == windows.InvalidHandle {
		return 0, windows.ERROR_INVALID_HANDLE
	}
	if len(buf) < int(d.info.InputReportLen) {
		return 0, fmt.Errorf("hid: input buffer length %d < %d", len(buf), d.info.InputReportLen)
	}
	if err := windows.ResetEvent(d.readEvent); err != nil {
		return 0, fmt.Errorf("ResetEvent: %w", err)
	}

	ov := windows.Overlapped{HEvent: d.readEvent}
	var n uint32
	err := windows.ReadFile(d.ioHandle, buf[:d.info.InputReportLen], &n, &ov)
	if err == nil {
		return int(n), nil
	}
	if err != windows.ERROR_IO_PENDING {
		return 0, fmt.Errorf("ReadFile: %w", err)
	}

	if err := waitOverlapped(d.ioHandle, &ov, d.readEvent, timeout, &n); err != nil {
		return 0, err
	}
	return int(n), nil
}

func waitOverlapped(h windows.Handle, ov *windows.Overlapped, ev windows.Handle, timeout time.Duration, transferred *uint32) error {
	ms := uint32(windows.INFINITE)
	if timeout > 0 {
		ms = uint32(timeout.Milliseconds())
		if ms == 0 {
			ms = 1
		}
	}

	waitStatus, err := windows.WaitForSingleObject(ev, ms)
	if waitStatus == uint32(windows.WAIT_TIMEOUT) {
		// Cancel pending I/O and wait for the kernel to release ov/buf before returning.
		_ = windows.CancelIoEx(h, ov)
		_ = windows.GetOverlappedResult(h, ov, transferred, true)
		return ErrTimeout
	}
	if waitStatus != windows.WAIT_OBJECT_0 {
		if err != nil {
			return fmt.Errorf("WaitForSingleObject: %w", err)
		}
		return fmt.Errorf("WaitForSingleObject: status 0x%x", waitStatus)
	}

	if err := windows.GetOverlappedResult(h, ov, transferred, false); err != nil {
		return fmt.Errorf("GetOverlappedResult: %w", err)
	}
	return nil
}

// SetFeature sends a single HID Feature report (including leading Report ID byte).
func (d *Device) SetFeature(report []byte) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed || d.featHandle == windows.InvalidHandle {
		return windows.ERROR_INVALID_HANDLE
	}
	if len(report) != int(d.info.FeatureReportLen) {
		return fmt.Errorf("hid: feature report length %d, want %d", len(report), d.info.FeatureReportLen)
	}
	ok, _, err := procHidDSetFeature.Call(
		uintptr(d.featHandle),
		uintptr(unsafe.Pointer(&report[0])),
		uintptr(len(report)),
	)
	if ok == 0 {
		return fmt.Errorf("HidD_SetFeature: %w", err)
	}
	return nil
}

// GetFeature reads a single HID Feature report into report (caller sets report[0] = Report ID).
func (d *Device) GetFeature(report []byte) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed || d.featHandle == windows.InvalidHandle {
		return windows.ERROR_INVALID_HANDLE
	}
	if len(report) != int(d.info.FeatureReportLen) {
		return fmt.Errorf("hid: feature report length %d, want %d", len(report), d.info.FeatureReportLen)
	}
	ok, _, err := procHidDGetFeature.Call(
		uintptr(d.featHandle),
		uintptr(unsafe.Pointer(&report[0])),
		uintptr(len(report)),
	)
	if ok == 0 {
		return fmt.Errorf("HidD_GetFeature: %w", err)
	}
	return nil
}

// GetInputReport fetches a single HID Input report synchronously over the USB
// control pipe (caller sets report[0] = Report ID).
func (d *Device) GetInputReport(report []byte) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return windows.ERROR_INVALID_HANDLE
	}
	h := d.featHandle
	if h == 0 || h == windows.InvalidHandle {
		h = d.ioHandle
	}
	if h == 0 || h == windows.InvalidHandle {
		return windows.ERROR_INVALID_HANDLE
	}
	if len(report) != int(d.info.InputReportLen) {
		return fmt.Errorf("hid: input report length %d, want %d", len(report), d.info.InputReportLen)
	}
	ok, _, err := procHidDGetInputReport.Call(
		uintptr(h),
		uintptr(unsafe.Pointer(&report[0])),
		uintptr(len(report)),
	)
	if ok == 0 {
		return fmt.Errorf("HidD_GetInputReport: %w", err)
	}
	return nil
}

// Close releases all native handles held by the Device.
func (d *Device) Close() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return nil
	}
	d.closed = true
	if d.ioHandle != 0 && d.ioHandle != windows.InvalidHandle {
		_ = windows.CancelIoEx(d.ioHandle, nil)
	}
	if d.writeEvent != 0 {
		_ = windows.CloseHandle(d.writeEvent)
	}
	if d.readEvent != 0 {
		_ = windows.CloseHandle(d.readEvent)
	}
	var featErr error
	if d.featHandle != 0 && d.featHandle != windows.InvalidHandle {
		featErr = windows.CloseHandle(d.featHandle)
	}
	if d.ioHandle != 0 && d.ioHandle != windows.InvalidHandle {
		return windows.CloseHandle(d.ioHandle)
	}
	return featErr
}
