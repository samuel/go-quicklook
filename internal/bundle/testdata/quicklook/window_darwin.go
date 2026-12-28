package main

/*
#cgo CFLAGS: -fobjc-arc -Wall
#cgo LDFLAGS: -framework AppKit -framework PDFKit -framework QuickLookUI -framework WebKit
#include <stdlib.h>
void chooseSetting(const char *value);
void viewFiles(void);
void viewDocuments(void);
*/
import "C"

import (
	"fmt"
	"os"

	"samuelks.com/quicklook/internal/settings"
)

// chooseSetting changes the menu with the value and clicks the checkbox in the app's window soon after it opens. It
// checks that the window shows a change to the file with the settings when the user returns to the app. Then it writes a
// picture of the window to standard output, and exits.
func chooseSetting(value string) {
	C.chooseSetting(C.CString(value)) // used until the process exits
}

// viewFiles checks the windows of two files that the app was started with, an image and one with an unknown type. Then
// it writes a picture of the image's window to standard output, and exits. If what is "documents", then it checks the
// windows of previews that aren't images instead.
func viewFiles(what string) {
	if what == "documents" {
		C.viewDocuments()
		return
	}
	C.viewFiles()
}

// changeFile changes a setting like goql does.
//
//export changeFile
func changeFile(name, value *C.char) {
	dir, err := settings.Dir("com.descolada.goql-test")
	if err == nil {
		err = settings.Change(dir, C.GoString(name), C.GoString(value))
	}
	if err != nil {
		fmt.Println(err)
		os.Exit(1)
	}
}
