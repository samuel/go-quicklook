package quicklook

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/png"
)

// Content types supported by [DataPreview]. Quick Look also accepts encoded images, such as
// "public.png" and "public.jpeg".
const (
	TypePDF       = "com.adobe.pdf"
	TypeHTML      = "public.html"
	TypeXML       = "public.xml"
	TypePlainText = "public.plain-text"
	TypeRTF       = "public.rtf"
)

// Preview is the content to display for a file. It's an [*ImagePreview], [*AudioPreview],
// [*DataPreview], or [*FilePreview].
type Preview interface {
	validate() error
}

// ImagePreview displays an image. In an extension it's written to a file in [os.TempDir], which is removed
// when it's not needed anymore.
type ImagePreview struct {
	// Title replaces the file name in the preview window when set.
	Title string
	Image image.Image
}

// maxSampleRate is far above the rates of audio files, and keeps the fields of a WAV file from overflowing.
const maxSampleRate = 1_000_000

// AudioPreview plays audio, with the same controls that Quick Look has for other audio files. In an extension
// it's written to a file in [os.TempDir], which is removed when it's not needed anymore. Use [FilePreview] for
// audio that's already in a format that Quick Look supports.
type AudioPreview struct {
	// Title replaces the file name in the preview window when set.
	Title string
	// SampleRate is the number of samples per second for each channel.
	SampleRate int
	// Channels is 1 for mono or 2 for stereo.
	Channels int
	// Samples has the left sample before the right one for stereo.
	Samples []int16
	// Picture is optional, and shown while the audio plays, such as text that describes it. The preview is then a
	// video in the shape of the picture. The user can turn it off if the app calls [AudioPicture]. Transparent parts
	// are black.
	Picture image.Image
}

// DataPreview displays a document that Quick Look supports.
type DataPreview struct {
	// Title replaces the file name in the preview window when set.
	Title string
	// ContentType is the uniform type identifier of Data. Text must be UTF-8.
	ContentType string
	Data        []byte
	// Width and Height are a hint for the initial size of the preview. They're optional.
	Width, Height int
	// Attachments are files used by an HTML preview. The key is an identifier that the HTML
	// refers to with a "cid:" URL, such as <img src="cid:logo">.
	Attachments map[string]Attachment
}

// Attachment is a file used by an HTML preview.
type Attachment struct {
	ContentType string // uniform type identifier
	Data        []byte
}

// ImageAttachment returns an attachment with the image encoded as PNG.
func ImageAttachment(m image.Image) (Attachment, error) {
	if err := validateImage(m); err != nil {
		return Attachment{}, err
	}
	var b bytes.Buffer
	if err := png.Encode(&b, m); err != nil {
		return Attachment{}, err
	}
	return Attachment{ContentType: "public.png", Data: b.Bytes()}, nil
}

// FilePreview displays a file in a format that Quick Look supports, including audio and video.
// Create temporary files in [os.TempDir], which is inside the extension's sandbox. The file is not
// removed after it's displayed.
type FilePreview struct {
	// Title replaces the file name in the preview window when set.
	Title string
	Path  string
}

func (p *ImagePreview) validate() error {
	if p == nil {
		return errNoPreview
	}
	return validateImage(p.Image)
}

func (p *AudioPreview) validate() error {
	if p == nil {
		return errNoPreview
	}
	if p.SampleRate <= 0 || p.SampleRate > maxSampleRate {
		return fmt.Errorf("quicklook: invalid sample rate %d", p.SampleRate)
	}
	if p.Channels != 1 && p.Channels != 2 {
		return fmt.Errorf("quicklook: audio has %d channels, want 1 or 2", p.Channels)
	}
	if len(p.Samples) == 0 {
		return errors.New("quicklook: audio is empty")
	}
	if len(p.Samples)%p.Channels != 0 {
		return errors.New("quicklook: audio ends with a partial frame")
	}
	if p.Picture != nil {
		return validateImage(p.Picture)
	}
	return nil
}

func (p *DataPreview) validate() error {
	if p == nil {
		return errNoPreview
	}
	if p.ContentType == "" {
		return errors.New("quicklook: data preview has no content type")
	}
	for id, a := range p.Attachments {
		if a.ContentType == "" {
			return fmt.Errorf("quicklook: attachment %q has no content type", id)
		}
	}
	return nil
}

func (p *FilePreview) validate() error {
	if p == nil {
		return errNoPreview
	}
	if p.Path == "" {
		return errors.New("quicklook: file preview has no path")
	}
	return nil
}

func validateImage(m image.Image) error {
	if m == nil {
		return errors.New("quicklook: handler returned no image")
	}
	if m.Bounds().Empty() {
		return errors.New("quicklook: image is empty")
	}
	return nil
}
