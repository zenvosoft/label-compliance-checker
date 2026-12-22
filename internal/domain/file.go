package domain

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"io"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"zenvosoft.com/label-compliance-checker/internal/platform/fault"
)

const (
	// MaxText is the longest label text in characters.
	MaxText = 60000
	maxXML  = 20 << 20 // unpacked size of the document part of a Word file
)

// ReadText takes the text out of an uploaded file: plain text in UTF-8,
// UTF-16 or Windows-1252, or a Word document (.docx).
func ReadText(raw []byte) (string, error) {
	switch {
	case bytes.HasPrefix(raw, []byte("PK\x03\x04")):
		return wordText(raw)
	case bytes.HasPrefix(raw, []byte("%PDF")):
		return "", fault.Invalid("file", "PDF files cannot be read. Copy the text from the PDF and paste it.")
	case bytes.HasPrefix(raw, []byte("\xff\xfe")), bytes.HasPrefix(raw, []byte("\xfe\xff")):
		big := raw[0] == 0xfe
		units := make([]uint16, 0, len(raw)/2)
		for i := 2; i+1 < len(raw); i += 2 {
			if big {
				units = append(units, uint16(raw[i])<<8|uint16(raw[i+1]))
			} else {
				units = append(units, uint16(raw[i+1])<<8|uint16(raw[i]))
			}
		}
		return string(utf16.Decode(units)), nil
	case bytes.IndexByte(raw, 0) >= 0:
		return "", fault.Invalid("file", "This is not a text file or a Word document.")
	case utf8.Valid(raw):
		return strings.TrimPrefix(string(raw), "\ufeff"), nil
	}
	var b strings.Builder
	for _, c := range raw {
		if c >= 0x80 && c < 0xa0 {
			b.WriteRune(windows1252[c-0x80])
		} else {
			b.WriteRune(rune(c))
		}
	}
	return b.String(), nil
}

var windows1252 = []rune("€\u0081‚ƒ„…†‡ˆ‰Š‹Œ\u008dŽ\u008f\u0090‘’“”•–—˜™š›œ\u009džŸ")

func wordText(raw []byte) (string, error) {
	bad := fault.Invalid("file", "The Word document could not be read.")
	z, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		return "", bad
	}
	for _, f := range z.File {
		if f.Name != "word/document.xml" {
			continue
		}
		r, err := f.Open()
		if err != nil {
			return "", bad
		}
		defer r.Close()
		d := xml.NewDecoder(io.LimitReader(r, maxXML))
		var b strings.Builder
		text, deleted := false, 0
		for {
			t, err := d.Token()
			if errors.Is(err, io.EOF) {
				return b.String(), nil
			}
			if err != nil {
				return "", bad
			}
			switch x := t.(type) {
			case xml.StartElement:
				switch x.Name.Local {
				case "t":
					text = true
				case "del": // deleted in tracked changes
					deleted++
				case "tab":
					b.WriteByte('\t')
				case "br", "cr":
					b.WriteByte('\n')
				}
			case xml.EndElement:
				switch x.Name.Local {
				case "t":
					text = false
				case "del":
					deleted--
				case "p":
					b.WriteByte('\n')
				}
			case xml.CharData:
				if text && deleted == 0 {
					b.Write(x)
				}
			}
		}
	}
	return "", bad
}
