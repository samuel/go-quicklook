package bundle

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"maps"
	"slices"
	"strings"

	"samuelks.com/quicklook/internal/settings"
)

type dict map[string]any

// encodePlist returns an XML property list with sorted keys.
func encodePlist(d dict) []byte {
	var b bytes.Buffer
	b.WriteString(xml.Header)
	b.WriteString(`<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">` + "\n")
	b.WriteString("<plist version=\"1.0\">\n")
	encodeValue(&b, d, 0)
	b.WriteString("</plist>\n")
	return b.Bytes()
}

func encodeValue(b *bytes.Buffer, v any, depth int) {
	indent := strings.Repeat("\t", depth)
	element := func(name, text string) {
		b.WriteString(indent + "<" + name + ">")
		xml.EscapeText(b, []byte(text)) //nolint:errcheck // writes to a bytes.Buffer don't fail
		b.WriteString("</" + name + ">\n")
	}
	switch v := v.(type) {
	case string:
		element("string", v)
	case int:
		element("integer", fmt.Sprint(v))
	case bool:
		fmt.Fprintf(b, "%s<%t/>\n", indent, v)
	case []string:
		values := make([]any, len(v))
		for i, s := range v {
			values[i] = s
		}
		encodeValue(b, values, depth)
	case []any:
		b.WriteString(indent + "<array>\n")
		for _, item := range v {
			encodeValue(b, item, depth+1)
		}
		b.WriteString(indent + "</array>\n")
	case dict:
		b.WriteString(indent + "<dict>\n")
		for _, key := range slices.Sorted(maps.Keys(v)) {
			b.WriteString("\t")
			element("key", key)
			encodeValue(b, v[key], depth+1)
		}
		b.WriteString(indent + "</dict>\n")
	default:
		panic(fmt.Sprintf("plist: unsupported type %T", v))
	}
}

// extension is one of the extensions in the app.
type extension struct {
	name  string // name of the bundle and suffix of its identifier
	label string // follows the name of the app in System Settings
	point string
	class string // Objective-C class in internal/shim
	types []string
	attrs dict
}

func (e *extension) bundleID(m *Manifest) string { return m.BundleID + "." + e.name }

// allExtensions returns the extensions that an app can have, without any types.
func allExtensions() []*extension {
	return []*extension{
		{
			name:  "preview",
			label: "Previews",
			point: "com.apple.quicklook.preview",
			class: "GQLPreviewProvider",
			attrs: dict{"QLIsDataBasedPreview": true, "QLSupportsSearchableItems": false},
		},
		{
			name:  "thumbnail",
			label: "Thumbnails",
			point: "com.apple.quicklook.thumbnail",
			class: "GQLThumbnailProvider",
			attrs: dict{"QLThumbnailMinimumDimension": 0},
		},
	}
}

// extensions returns the extensions that the manifest needs.
func (m *Manifest) extensions() []*extension {
	all := allExtensions()
	preview, thumbnail := all[0], all[1]
	for _, t := range m.Types {
		if t.Preview {
			preview.types = append(preview.types, t.ID)
		}
		if t.Thumbnail {
			thumbnail.types = append(thumbnail.types, t.ID)
		}
	}
	return slices.DeleteFunc(all, func(e *extension) bool { return len(e.types) == 0 })
}

func (m *Manifest) commonInfo(id, packageType string) dict {
	d := dict{
		"CFBundleDevelopmentRegion":     "en",
		"CFBundleDisplayName":           m.Name,
		"CFBundleExecutable":            m.Name,
		"CFBundleIdentifier":            id,
		"CFBundleInfoDictionaryVersion": "6.0",
		"CFBundleName":                  m.Name,
		"CFBundlePackageType":           packageType,
		"CFBundleShortVersionString":    m.Version,
		"CFBundleSupportedPlatforms":    []string{"MacOSX"},
		"CFBundleVersion":               m.Version,
		"LSMinimumSystemVersion":        m.MinimumOS,
	}
	if m.Copyright != "" {
		d["NSHumanReadableCopyright"] = m.Copyright
	}
	return d
}

func (m *Manifest) appInfo(src *Source) dict {
	d := m.commonInfo(m.BundleID, "APPL")
	d["NSHighResolutionCapable"] = true
	if src != nil {
		d[sourceKey] = dict{"Package": src.Package, "Version": src.Version, "Sum": src.Sum}
	}
	for _, t := range m.Types {
		if t.Preview || t.Open {
			document := dict{
				"CFBundleTypeRole":   "Viewer",
				"LSHandlerRank":      t.handlerRank(),
				"LSItemContentTypes": []string{t.ID},
			}
			if t.Description != "" {
				document["CFBundleTypeName"] = t.Description
			}
			list, _ := d["CFBundleDocumentTypes"].([]any)
			d["CFBundleDocumentTypes"] = append(list, document)
		}
		var key string
		switch t.Declare {
		case DeclareImported:
			key = "UTImportedTypeDeclarations"
		case DeclareExported:
			key = "UTExportedTypeDeclarations"
		default:
			continue
		}
		tags := dict{}
		if len(t.Extensions) != 0 {
			tags["public.filename-extension"] = t.Extensions
		}
		if len(t.MIMETypes) != 0 {
			tags["public.mime-type"] = t.MIMETypes
		}
		declaration := dict{
			"UTTypeIdentifier":       t.ID,
			"UTTypeDescription":      t.Description,
			"UTTypeConformsTo":       t.ConformsTo,
			"UTTypeTagSpecification": tags,
		}
		if t.ReferenceURL != "" {
			declaration["UTTypeReferenceURL"] = t.ReferenceURL
		}
		list, _ := d[key].([]any)
		d[key] = append(list, declaration)
	}
	return d
}

// handlerRank returns whether Finder offers the app to open files of a type. An alternate handler only becomes the default
// if no other app has the same type. That includes a type that conforms to text, which the user would rather open in
// an editor. Without a rank, the user can still choose the app or drop files on it.
func (t *Type) handlerRank() string {
	if t.Open || slices.Contains(t.ConformsTo, "public.image") {
		return "Alternate"
	}
	return "None"
}

func (m *Manifest) extensionInfo(e *extension) dict {
	d := m.commonInfo(e.bundleID(m), "XPC!")
	d["CFBundleDisplayName"] = m.Name + " " + e.label
	attrs := maps.Clone(e.attrs)
	attrs["QLSupportedContentTypes"] = e.types
	d["NSExtension"] = dict{
		"NSExtensionAttributes":      attrs,
		"NSExtensionPointIdentifier": e.point,
		"NSExtensionPrincipalClass":  e.class,
	}
	return d
}

const (
	sandboxEntitlement = "com.apple.security.app-sandbox"
	// openEntitlement gives access to files that the user opens.
	openEntitlement = "com.apple.security.files.user-selected.read-only"
)

// fileEntitlement gives access to files outside of the sandbox. The paths are relative to the home directory.
const fileEntitlement = "com.apple.security.temporary-exception.files.home-relative-path"

func (m *Manifest) appEntitlements() dict {
	return dict{
		sandboxEntitlement:              true,
		openEntitlement:                 true,
		fileEntitlement + ".read-write": m.settingsPaths(),
	}
}

// settingsPaths returns the directory with the app's settings for an entitlement.
func (m *Manifest) settingsPaths() []any {
	return []any{"/" + settings.RelativeDir(m.BundleID) + "/"} // the slash at the end includes its files
}

func (m *Manifest) extensionEntitlements() dict {
	return dict{
		sandboxEntitlement:             true,
		openEntitlement:                true,
		fileEntitlement + ".read-only": m.settingsPaths(),
	}
}
