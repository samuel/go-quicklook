// Command example is an extension for testing the build tool.
package main

import (
	"context"
	"os"

	"samuelks.com/quicklook"
)

func main() {
	quicklook.Handle("com.example.goql.note", quicklook.Handler{
		Preview: func(_ context.Context, req *quicklook.Request) (quicklook.Preview, error) {
			b, err := os.ReadFile(req.Path)
			return &quicklook.DataPreview{ContentType: quicklook.TypePlainText, Data: b}, err
		},
	})
	quicklook.Main()
}
