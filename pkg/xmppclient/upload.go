package xmppclient

import (
	"bytes"
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"xmppmatrixbridge/pkg/xmppproto"
)

const nsUpload = "urn:xmpp:http:upload:0" // XEP-0363

type uploadRequest struct {
	XMLName     xml.Name `xml:"urn:xmpp:http:upload:0 request"`
	Filename    string   `xml:"filename,attr"`
	Size        int64    `xml:"size,attr"`
	ContentType string   `xml:"content-type,attr,omitempty"`
}

type uploadSlot struct {
	XMLName xml.Name `xml:"urn:xmpp:http:upload:0 slot"`
	Put     struct {
		URL     string `xml:"url,attr"`
		Headers []struct {
			Name  string `xml:"name,attr"`
			Value string `xml:",chardata"`
		} `xml:"header"`
	} `xml:"put"`
	Get struct {
		URL string `xml:"url,attr"`
	} `xml:"get"`
}

type discoItems struct {
	XMLName xml.Name `xml:"http://jabber.org/protocol/disco#items query"`
	Items   []struct {
		JID string `xml:"jid,attr"`
	} `xml:"item"`
}

// UploadService is an HTTP upload component and its size limit (0 if none announced).
type UploadService struct {
	JID     string
	MaxSize int64
}

// FindUploadService looks for an XEP-0363 service on the user's server and its components.
func (c *Client) FindUploadService(ctx context.Context) (*UploadService, error) {
	domain := c.JID.Domainpart()
	candidates := []string{domain}
	var items discoItems
	if err := c.IQ(ctx, domain, "get", &discoItems{}, &items); err == nil {
		for _, item := range items.Items {
			candidates = append(candidates, item.JID)
		}
	}
	for _, candidate := range candidates {
		info, err := c.DiscoInfo(ctx, candidate)
		if err != nil || !info.HasFeature(nsUpload) {
			continue
		}
		return &UploadService{JID: candidate, MaxSize: uploadMaxSize(info)}, nil
	}
	return nil, fmt.Errorf("the server has no HTTP upload service")
}

// uploadMaxSize reads max-file-size from the service's XEP-0128 extended disco info.
func uploadMaxSize(info *xmppproto.DiscoInfo) int64 {
	for _, form := range info.Forms {
		isUpload := false
		for _, field := range form.Fields {
			if field.Var == "FORM_TYPE" && len(field.Values) > 0 && field.Values[0] == nsUpload {
				isUpload = true
			}
		}
		if !isUpload {
			continue
		}
		for _, field := range form.Fields {
			if field.Var == "max-file-size" && len(field.Values) > 0 {
				size, _ := strconv.ParseInt(strings.TrimSpace(field.Values[0]), 10, 64)
				return size
			}
		}
	}
	return 0
}

// Upload stores data on the HTTP upload service and returns the URL to share.
func (c *Client) Upload(ctx context.Context, service *UploadService, httpClient *http.Client, filename, contentType string, data []byte) (string, error) {
	if service.MaxSize > 0 && int64(len(data)) > service.MaxSize {
		return "", fmt.Errorf("file is too large for the server (%d > %d bytes)", len(data), service.MaxSize)
	}
	var slot uploadSlot
	err := c.IQ(ctx, service.JID, "get", &uploadRequest{
		Filename:    filename,
		Size:        int64(len(data)),
		ContentType: contentType,
	}, &slot)
	if err != nil {
		return "", fmt.Errorf("failed to request upload slot: %w", err)
	}
	if !strings.HasPrefix(slot.Put.URL, "https://") || !strings.HasPrefix(slot.Get.URL, "https://") {
		return "", fmt.Errorf("upload slot doesn't use HTTPS")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, slot.Put.URL, bytes.NewReader(data))
	if err != nil {
		return "", err
	}
	req.ContentLength = int64(len(data))
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	for _, h := range slot.Put.Headers {
		// XEP-0363 only allows these headers, so a hostile server can't inject others.
		switch http.CanonicalHeaderKey(h.Name) {
		case "Authorization", "Cookie", "Expires":
			req.Header.Set(h.Name, strings.ReplaceAll(strings.ReplaceAll(h.Value, "\r", ""), "\n", ""))
		}
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("failed to upload file: %w", err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64*1024))
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return "", fmt.Errorf("upload failed with HTTP %d", resp.StatusCode)
	}
	return slot.Get.URL, nil
}
