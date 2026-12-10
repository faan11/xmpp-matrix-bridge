package connector

import (
	"mime"
	"net/http"
	"path"
	"strings"
)

// mediaTypes maps the file extensions chat clients use to MIME types. Go only
// knows a few types by itself and reads the rest from /etc/mime.types, which
// minimal systems (like the Alpine Docker image) don't have; without this,
// a voice message from Conversations (.m4a, .oga) would arrive as a video or
// a generic file.
var mediaTypes = map[string]string{
	".jpg":  "image/jpeg",
	".jpeg": "image/jpeg",
	".png":  "image/png",
	".gif":  "image/gif",
	".webp": "image/webp",
	".heic": "image/heic",
	".heif": "image/heif",
	".avif": "image/avif",
	".bmp":  "image/bmp",
	".svg":  "image/svg+xml",
	".tif":  "image/tiff",
	".tiff": "image/tiff",

	".mp4":  "video/mp4",
	".m4v":  "video/mp4",
	".mov":  "video/quicktime",
	".webm": "video/webm",
	".mkv":  "video/x-matroska",
	".3gp":  "video/3gpp",
	".avi":  "video/x-msvideo",
	".ogv":  "video/ogg",

	".m4a":  "audio/mp4",
	".aac":  "audio/aac",
	".mp3":  "audio/mpeg",
	".ogg":  "audio/ogg",
	".oga":  "audio/ogg",
	".opus": "audio/ogg",
	".wav":  "audio/wav",
	".flac": "audio/flac",
	".amr":  "audio/amr",
	".weba": "audio/webm",

	".pdf": "application/pdf",
	".txt": "text/plain",
	".zip": "application/zip",
}

// extensionsByType is the extension to give a file of each type, for files
// from Matrix without one (voice messages from Element are "Voice message").
var extensionsByType = map[string]string{
	"image/jpeg":       ".jpg",
	"image/png":        ".png",
	"image/gif":        ".gif",
	"image/webp":       ".webp",
	"image/heic":       ".heic",
	"image/heif":       ".heif",
	"image/avif":       ".avif",
	"image/bmp":        ".bmp",
	"image/svg+xml":    ".svg",
	"image/tiff":       ".tiff",
	"video/mp4":        ".mp4",
	"video/quicktime":  ".mov",
	"video/webm":       ".webm",
	"video/x-matroska": ".mkv",
	"video/3gpp":       ".3gp",
	"video/ogg":        ".ogv",
	"audio/mp4":        ".m4a",
	"audio/x-m4a":      ".m4a",
	"audio/aac":        ".aac",
	"audio/mpeg":       ".mp3",
	"audio/ogg":        ".ogg",
	"audio/opus":       ".opus",
	"audio/wav":        ".wav",
	"audio/x-wav":      ".wav",
	"audio/flac":       ".flac",
	"audio/amr":        ".amr",
	"audio/webm":       ".weba",
	"application/pdf":  ".pdf",
	"text/plain":       ".txt",
	"application/zip":  ".zip",
}

// mimeTypeByExtension returns the MIME type for the file name's extension, or "".
func mimeTypeByExtension(fileName string) string {
	ext := strings.ToLower(path.Ext(fileName))
	if ext == "" {
		return ""
	}
	if t, ok := mediaTypes[ext]; ok {
		return t
	}
	return baseMimeType(mime.TypeByExtension(ext))
}

// knownMediaType returns the type of a common media extension, or "". For
// files from XMPP it beats the type the upload server declares, which some
// servers guess (e.g. video/mp4 for .m4a voice messages).
func knownMediaType(fileName string) string {
	return mediaTypes[strings.ToLower(path.Ext(fileName))]
}

// baseMimeType drops parameters such as charset, and lowercases.
func baseMimeType(t string) string {
	if t == "" {
		return ""
	}
	if parsed, _, err := mime.ParseMediaType(t); err == nil {
		return parsed
	}
	return strings.ToLower(strings.TrimSpace(strings.SplitN(t, ";", 2)[0]))
}

// detectMimeType picks the type of a downloaded file: the declared type
// (from the HTTP response) unless it's missing or generic, then the file
// extension, then the content.
func detectMimeType(fileName, declared string, data []byte) string {
	t := baseMimeType(declared)
	if t == "" || t == "application/octet-stream" || t == "binary/octet-stream" {
		t = mimeTypeByExtension(fileName)
	}
	if t == "" {
		t = baseMimeType(http.DetectContentType(data))
	}
	if t == "application/ogg" {
		// Ogg files in chats are voice messages, unless the name says video.
		if mimeTypeByExtension(fileName) == "video/ogg" {
			return "video/ogg"
		}
		return "audio/ogg"
	}
	return t
}

// withExtension adds the usual extension for mimeType to a file name that
// has none, since XMPP clients decide how to show a file by the extension in
// its link.
func withExtension(fileName, mimeType string) string {
	fileName = strings.TrimSpace(fileName)
	if fileName == "" {
		fileName = "file"
	}
	if path.Ext(fileName) != "" {
		return fileName
	}
	t := baseMimeType(mimeType)
	if ext, ok := extensionsByType[t]; ok {
		return fileName + ext
	}
	if exts, _ := mime.ExtensionsByType(t); len(exts) > 0 {
		return fileName + exts[0]
	}
	return fileName
}
