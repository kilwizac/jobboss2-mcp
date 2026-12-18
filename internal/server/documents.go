package server

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"strings"

	"github.com/kilwizac/jobboss2-mcp/internal/jobboss2"
	"github.com/kilwizac/jobboss2-mcp/internal/jsonvalue"
)

type formPart struct {
	name        string
	value       string
	fileName    string
	contentType string
	data        []byte
	isFile      bool
}

// documentForm builds the multipart body for jobboss2_attach_document.
func documentForm(args *jsonvalue.Object) (*jobboss2.Body, error) {
	file := objectArgumentOrNil(args, "file")
	repositoryID, hasRepositoryID := args.Get("repositoryId")
	folderID, hasFolderID := args.Get("folderId")
	if (file == nil) == !hasRepositoryID {
		return nil, jobboss2.NewInputError("Provide either file or repositoryId")
	}
	if hasFolderID && file == nil {
		return nil, jobboss2.NewInputError("folderId applies only to an uploaded file")
	}

	var parts []formPart
	if hasRepositoryID {
		parts = append(parts, formPart{name: "repositoryId", value: jsonvalue.String(repositoryID)})
	}
	if file != nil {
		data, err := base64.StdEncoding.DecodeString(stringArgument(file, "base64"))
		if err != nil {
			return nil, jobboss2.NewInputError("file.base64 is not valid base64")
		}
		parts = append(parts, formPart{
			name:        "file",
			fileName:    stringArgument(file, "fileName"),
			contentType: blobType(stringArgument(file, "contentType")),
			data:        data,
			isFile:      true,
		})
	}
	if hasFolderID {
		parts = append(parts, formPart{name: "folderId", value: jsonvalue.String(folderID)})
	}
	return multipartBody(parts)
}

// blobType normalizes a content type the way the Blob constructor does, falling
// back to application/octet-stream like fetch's multipart encoder.
func blobType(contentType string) string {
	for i := 0; i < len(contentType); i++ {
		if contentType[i] < 0x20 || contentType[i] > 0x7e {
			return "application/octet-stream"
		}
	}
	if contentType == "" {
		return "application/octet-stream"
	}
	return strings.ToLower(contentType)
}

var (
	lineBreaks       = strings.NewReplacer("\r\n", "\r\n", "\r", "\r\n", "\n", "\r\n")
	dispositionValue = strings.NewReplacer("\n", "%0A", "\r", "%0D", "\"", "%22")
)

// multipartBody encodes parts as multipart/form-data the way fetch encodes a
// FormData body.
func multipartBody(parts []formPart) (*jobboss2.Body, error) {
	random := make([]byte, 16)
	if _, err := rand.Read(random); err != nil {
		return nil, err
	}
	boundary := "----formdata-jobboss2-" + hex.EncodeToString(random)

	var body bytes.Buffer
	for _, part := range parts {
		body.WriteString("--" + boundary + "\r\nContent-Disposition: form-data; name=\"")
		body.WriteString(dispositionValue.Replace(lineBreaks.Replace(part.name)))
		body.WriteString("\"")
		if part.isFile {
			if part.fileName != "" {
				body.WriteString("; filename=\"" + dispositionValue.Replace(part.fileName) + "\"")
			}
			body.WriteString("\r\nContent-Type: " + part.contentType + "\r\n\r\n")
			body.Write(part.data)
			body.WriteString("\r\n")
		} else {
			body.WriteString("\r\n\r\n" + lineBreaks.Replace(part.value) + "\r\n")
		}
	}
	body.WriteString("--" + boundary + "--\r\n")
	return &jobboss2.Body{ContentType: "multipart/form-data; boundary=" + boundary, Data: body.Bytes()}, nil
}
