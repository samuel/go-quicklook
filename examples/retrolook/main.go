// Command retrolook is a Quick Look extension for old graphics formats.
package main

import (
	"samuelks.com/macpaint"
	"samuelks.com/pcx"
	"samuelks.com/psp"
	"samuelks.com/quicklook"
)

func init() {
	quicklook.Handle("com.descolada.retrolook.pcx", quicklook.ImageHandler(pcx.Decode, pcx.DecodeConfig))
	quicklook.Handle("com.descolada.retrolook.paintshoppro", quicklook.ImageHandler(psp.Decode, psp.DecodeConfig))
	quicklook.Handle("com.descolada.retrolook.macpaint", quicklook.ImageHandler(macpaint.Decode, macpaint.DecodeConfig))
	quicklook.Handle("com.descolada.retrolook.ansi", quicklook.Handler{Preview: previewANSI, Thumbnail: thumbnailANSI})
}

func main() {
	quicklook.Main()
}
