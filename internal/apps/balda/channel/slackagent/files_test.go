//go:build unit || (!integration && !e2e)

package slackagent

import (
	"context"
	"strings"
	"testing"
)

func TestFileRefDescriptorClassifiesImagesAndDocuments(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		file     FileRef
		kind     string
		fileName string
	}{
		{name: "image", file: FileRef{ID: "F1", Name: "photo.png", MIMEType: "image/png"}, kind: "photo", fileName: "photo.png"},
		{name: "document title fallback", file: FileRef{ID: "F2", Title: "report.pdf", MIMEType: "application/pdf"}, kind: "document", fileName: "report.pdf"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := test.file.descriptor()
			if string(got.Kind) != test.kind || got.FileName != test.fileName || got.FileID != test.file.ID {
				t.Fatalf("descriptor() = %+v, want kind=%s filename=%s", got, test.kind, test.fileName)
			}
		})
	}
}

func TestClientDownloadFileRejectsUnsafeURLWithoutSecrets(t *testing.T) {
	t.Parallel()
	const (
		token      = "xoxb-never-leak"
		privateURL = "http://files.slack.com/files-pri/private-secret"
	)
	client := NewClient(token)

	_, err := client.DownloadFile(context.Background(), FileRef{ID: "F123", privateDownloadURL: privateURL})
	if err == nil {
		t.Fatal("DownloadFile() error = nil, want unsafe URL failure")
	}
	if IsRetryableSlackError(err) {
		t.Fatalf("unsafe URL error was classified retryable: %v", err)
	}
	if strings.Contains(err.Error(), token) || strings.Contains(err.Error(), privateURL) || strings.Contains(err.Error(), "private-secret") {
		t.Fatalf("error leaked private material: %v", err)
	}
}
