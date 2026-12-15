package apitest

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"strings"
)

// PDF is the smallest file a PDF viewer accepts as one (an empty page); invented, like everything here.
var PDF = []byte("%PDF-1.4\n1 0 obj<</Type/Catalog/Pages 2 0 R>>endobj\n2 0 obj<</Type/Pages/Kids[3 0 R]/Count 1>>endobj\n" +
	"3 0 obj<</Type/Page/Parent 2 0 R/MediaBox[0 0 200 200]>>endobj\ntrailer<</Root 1 0 R>>\n%%EOF\n")

// Picture is a small invented picture: one colour all over.
func Picture(width, height int) image.Image {
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	draw.Draw(img, img.Bounds(), image.NewUniform(color.RGBA{200, 30, 30, 255}), image.Point{}, draw.Src)
	return img
}

// JPEG is Picture as a JPEG file.
func JPEG(width, height int) []byte {
	var out bytes.Buffer
	if err := jpeg.Encode(&out, Picture(width, height), nil); err != nil {
		panic(err) // writing to memory
	}
	return out.Bytes()
}

// File is a file as a browser uploads it.
type File struct {
	Name, ContentType string
	Data              []byte
}

// inFormHeader escapes a file's name as browsers and Python's httpx do.
var inFormHeader = strings.NewReplacer(`"`, "%22", "\r", "%0D", "\n", "%0A", `\`, `\\`)

// SendFile uploads a file for the thing, in the page's order of the form: the file, then its kind.
func (w *World) SendFile(headers Headers, thing map[string]any, kind string, f File) *Response {
	w.t.Helper()
	return w.Serve(w.FileRequest(headers, thing, kind, f))
}

// FileRequest is the request of SendFile, not sent yet.
func (w *World) FileRequest(headers Headers, thing map[string]any, kind string, f File) *http.Request {
	w.t.Helper()
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	part, err := form.CreatePart(textproto.MIMEHeader{
		"Content-Disposition": {`form-data; name="file"; filename="` + inFormHeader.Replace(f.Name) + `"`},
		"Content-Type":        {f.ContentType},
	})
	if err == nil {
		_, err = part.Write(f.Data)
	}
	if err == nil {
		err = form.WriteField("kind", kind)
	}
	if err == nil {
		err = form.Close()
	}
	if err != nil {
		w.t.Fatal(err)
	}
	return FormRequest(headers, thing, form.FormDataContentType(), &body)
}

// SendForm is SendFile with the request's body as it is.
func (w *World) SendForm(headers Headers, thing map[string]any, contentType string, body []byte) *Response {
	w.t.Helper()
	return w.Serve(FormRequest(headers, thing, contentType, bytes.NewReader(body)))
}

// FormRequest is the request of SendForm, not sent yet; the body is read as the handler asks for it.
func FormRequest(headers Headers, thing map[string]any, contentType string, body io.Reader) *http.Request {
	return newRequest(http.MethodPost, "/api/things/"+thing["id"].(string)+"/attachments", body,
		[]Headers{{"Content-Type": contentType}, headers, CSRF})
}

// Upload is a file attached through the API (a small PDF, or else a small JPEG): its JSON as the app answers it.
func (w *World) Upload(headers Headers, thing map[string]any, kind string, pdf bool) map[string]any {
	w.t.Helper()
	f := File{Name: "foto.jpg", ContentType: "image/jpeg", Data: JPEG(40, 20)}
	if pdf {
		f = File{Name: "beleg.pdf", ContentType: "application/pdf", Data: PDF}
	}
	r := w.SendFile(headers, thing, kind, f)
	if r.Status != http.StatusCreated {
		w.t.Fatalf("uploading a %s: %d %s", kind, r.Status, r.Body)
	}
	return r.JSON()
}
