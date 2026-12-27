package main

/*
#cgo CFLAGS: -fobjc-arc -Wall
#cgo LDFLAGS: -framework AppKit
#include <stdlib.h>
void chooseSetting(const char *value);
*/
import "C"

// chooseSetting changes the menu with the value and clicks the checkbox in the app's window soon after it opens. Then
// it writes a picture of the window to standard output, and closes it.
func chooseSetting(value string) {
	C.chooseSetting(C.CString(value)) // used until the process exits
}
