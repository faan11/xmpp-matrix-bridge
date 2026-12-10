package connector

import (
	"bytes"
	"context"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"path"
	"strings"
	"syscall"
	"time"

	"github.com/rs/zerolog"
	"go.mau.fi/util/random"
	"maunium.net/go/mautrix/bridgev2"
	"maunium.net/go/mautrix/event"

	"xmppmatrixbridge/pkg/omemo"
	"xmppmatrixbridge/pkg/xmppclient"
	"xmppmatrixbridge/pkg/xmppproto"
)

const defaultMaxFileSize = 50 * 1024 * 1024

var _ bridgev2.MaxFileSizeingNetwork = (*XMPPConnector)(nil)

func (xc *XMPPConnector) SetMaxFileSize(maxSize int64) {
	xc.maxFileSize = maxSize
}

func (xc *XMPPConnector) getMaxFileSize() int64 {
	if xc.maxFileSize > 0 {
		return xc.maxFileSize
	}
	return defaultMaxFileSize
}

// newMediaHTTPClient returns the client for downloading attachments and
// uploading to XEP-0363 services. URLs come from remote users, so unless
// allowPrivate is set it refuses to connect to loopback, private and
// link-local addresses, to keep remote users from probing the bridge's network.
func newMediaHTTPClient(allowPrivate bool) *http.Client {
	dialer := &net.Dialer{Timeout: 30 * time.Second}
	if !allowPrivate {
		dialer.Control = func(network, address string, _ syscall.RawConn) error {
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return err
			}
			ip, err := netip.ParseAddr(host)
			if err != nil {
				return err
			}
			ip = ip.Unmap()
			if ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
				ip.IsUnspecified() || ip.IsMulticast() || ip.IsInterfaceLocalMulticast() {
				return fmt.Errorf("refusing to connect to non-public address %s", ip)
			}
			return nil
		}
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	transport.DialContext = dialer.DialContext
	return &http.Client{Timeout: 5 * time.Minute, Transport: transport}
}

// convertOOB turns a XEP-0066 attachment into a Matrix media message.
// It only does so when the body is the URL itself, which is how XMPP clients
// mark a message as "just a file"; otherwise the text is kept as is.
// It returns nil if the message is not a file or the file can't be fetched.
func (c *XMPPClient) convertOOB(ctx context.Context, portal *bridgev2.Portal, intent bridgev2.MatrixAPI, msg *xmppproto.Message) *event.MessageEventContent {
	if len(msg.OOB) == 0 {
		return nil
	}
	oob := msg.OOB[0]
	body := strings.TrimSpace(msg.Text())
	if body != "" && body != oob.URL {
		return nil
	}
	log := zerolog.Ctx(ctx).With().Str("oob_url", oob.URL).Logger()
	u, err := url.Parse(oob.URL)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") {
		// aesgcm:// links are handled by convertAESGCM.
		return nil
	}
	data, mimeType, err := downloadLimited(ctx, c.Main.httpClient, oob.URL, c.Main.getMaxFileSize())
	if err != nil {
		log.Warn().Err(err).Msg("Failed to download attachment")
		return nil
	}
	content, err := c.uploadToMatrix(ctx, portal, intent, data, fileNameFromURL(u), mimeType)
	if err != nil {
		log.Err(err).Msg("Failed to upload attachment to Matrix")
		return nil
	}
	return content
}

// convertAESGCM turns a message whose body is an aesgcm:// link (an
// attachment in an OMEMO chat, XEP-0454) into a Matrix media message.
func (c *XMPPClient) convertAESGCM(ctx context.Context, portal *bridgev2.Portal, intent bridgev2.MatrixAPI, msg *xmppproto.Message) *event.MessageEventContent {
	httpsURL, fragment, ok := omemo.ParseAESGCMURL(msg.Text())
	if !ok {
		return nil
	}
	log := zerolog.Ctx(ctx)
	u, err := url.Parse(httpsURL)
	if err != nil {
		return nil
	}
	encrypted, _, err := downloadLimited(ctx, c.Main.httpClient, httpsURL, c.Main.getMaxFileSize()+16)
	if err != nil {
		log.Warn().Err(err).Msg("Failed to download encrypted attachment")
		return nil
	}
	data, err := omemo.DecryptFile(encrypted, fragment)
	if err != nil {
		log.Warn().Err(err).Msg("Failed to decrypt attachment")
		return nil
	}
	content, err := c.uploadToMatrix(ctx, portal, intent, data, fileNameFromURL(u), "")
	if err != nil {
		log.Err(err).Msg("Failed to upload attachment to Matrix")
		return nil
	}
	return content
}

func fileNameFromURL(u *url.URL) string {
	fileName := path.Base(u.Path)
	if unescaped, err := url.PathUnescape(fileName); err == nil {
		fileName = unescaped
	}
	if fileName == "" || fileName == "/" || fileName == "." {
		fileName = "file"
	}
	return fileName
}

// uploadToMatrix uploads a file for a media message. An empty or generic
// mimeType is guessed from the file name or content.
func (c *XMPPClient) uploadToMatrix(ctx context.Context, portal *bridgev2.Portal, intent bridgev2.MatrixAPI, data []byte, fileName, mimeType string) (*event.MessageEventContent, error) {
	if known := knownMediaType(fileName); known != "" {
		mimeType = known
	}
	mimeType = detectMimeType(fileName, mimeType, data)
	fileName = withExtension(fileName, mimeType)
	content := &event.MessageEventContent{
		MsgType:  msgTypeForMime(mimeType),
		Body:     fileName,
		FileName: fileName,
		Info: &event.FileInfo{
			MimeType: mimeType,
			Size:     len(data),
		},
	}
	if content.MsgType == event.MsgImage {
		if cfg, _, err := image.DecodeConfig(bytes.NewReader(data)); err == nil {
			content.Info.Width = cfg.Width
			content.Info.Height = cfg.Height
		}
	}
	var err error
	content.URL, content.File, err = intent.UploadMedia(ctx, portal.MXID, data, fileName, mimeType)
	if err != nil {
		return nil, err
	}
	return content, nil
}

func msgTypeForMime(mimeType string) event.MessageType {
	switch {
	case strings.HasPrefix(mimeType, "image/"):
		return event.MsgImage
	case strings.HasPrefix(mimeType, "video/"):
		return event.MsgVideo
	case strings.HasPrefix(mimeType, "audio/"):
		return event.MsgAudio
	default:
		return event.MsgFile
	}
}

func downloadLimited(ctx context.Context, httpClient *http.Client, fileURL string, maxSize int64) ([]byte, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fileURL, nil)
	if err != nil {
		return nil, "", err
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, "", fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	if resp.ContentLength > maxSize {
		return nil, "", fmt.Errorf("file too large (%d bytes)", resp.ContentLength)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxSize+1))
	if err != nil {
		return nil, "", err
	}
	if int64(len(data)) > maxSize {
		return nil, "", fmt.Errorf("file larger than %d bytes", maxSize)
	}
	mimeType, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	return data, mimeType, nil
}

// uploadMatrixMedia copies a Matrix attachment to the user's XMPP upload
// service and returns the URL to send. For OMEMO chats the file is uploaded
// encrypted under a random name, and the URL is an aesgcm:// link.
func (c *XMPPClient) uploadMatrixMedia(ctx context.Context, conn *xmppclient.Client, content *event.MessageEventContent, encrypt bool) (string, error) {
	uri := content.URL
	if content.File != nil {
		uri = content.File.URL
	}
	data, err := c.Main.Bridge.Bot.DownloadMedia(ctx, uri, content.File)
	if err != nil {
		return "", fmt.Errorf("failed to download media from Matrix: %w", err)
	}
	service, err := c.getUploadService(ctx, conn)
	if err != nil {
		return "", err
	}
	fileName := content.FileName
	if fileName == "" {
		fileName = content.Body
	}
	mimeType := ""
	if content.Info != nil {
		mimeType = content.Info.MimeType
	}
	mimeType = detectMimeType(fileName, mimeType, data)
	fileName = withExtension(path.Base(fileName), mimeType)
	if !encrypt {
		return conn.Upload(ctx, service, c.Main.httpClient, fileName, mimeType, data)
	}
	encrypted, fragment, err := omemo.EncryptFile(data)
	if err != nil {
		return "", err
	}
	// Clients pick the file type from the extension in the link.
	name := random.String(24) + strings.ToLower(path.Ext(fileName))
	fileURL, err := conn.Upload(ctx, service, c.Main.httpClient, name, "application/octet-stream", encrypted)
	if err != nil {
		return "", err
	}
	return omemo.MakeAESGCMURL(fileURL, fragment)
}

func (c *XMPPClient) getUploadService(ctx context.Context, conn *xmppclient.Client) (*xmppclient.UploadService, error) {
	c.uploadLock.Lock()
	defer c.uploadLock.Unlock()
	if c.uploadService != nil && c.uploadServiceConn == conn {
		return c.uploadService, nil
	}
	service, err := conn.FindUploadService(ctx)
	if err != nil {
		return nil, err
	}
	c.uploadService, c.uploadServiceConn = service, conn
	return service, nil
}
