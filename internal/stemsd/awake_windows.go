package stemsd

import (
	"runtime"

	"golang.org/x/sys/windows"
)

const (
	esContinuous     = 0x80000000
	esSystemRequired = 0x00000001
)

var setThreadExecutionState = windows.NewLazySystemDLL("kernel32.dll").NewProc("SetThreadExecutionState")

// holdAwake asks Windows to keep the system on. The request belongs to a thread and ends with it, so a thread of its own holds it.
func holdAwake() (func(), error) {
	if err := setThreadExecutionState.Find(); err != nil {
		return nil, err
	}
	asked, stop := make(chan error, 1), make(chan struct{})
	go func() {
		runtime.LockOSThread() // never unlocked: the thread goes with this goroutine
		if r, _, err := setThreadExecutionState.Call(esContinuous | esSystemRequired); r == 0 {
			asked <- err
			return
		}
		asked <- nil
		<-stop
		_, _, _ = setThreadExecutionState.Call(esContinuous)
	}()
	if err := <-asked; err != nil {
		return nil, err
	}
	return func() { close(stop) }, nil
}
