package slack

import (
	"bytes"
	"context"
	_ "embed"
	"mime/multipart"
	"net/http"
)

//go:embed avatar.png
var Avatar []byte

func SetIcon(ctx context.Context, token, appID string, image []byte) error {
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	form.WriteField("app_id", appID)
	part, err := form.CreateFormFile("file", "avatar.png")
	if err != nil {
		return err
	}
	part.Write(image)
	if err := form.Close(); err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, APIBase+"apps.icon.set", &body)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", form.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+token)
	return do(req, "apps.icon.set", nil)
}
