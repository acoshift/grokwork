package web

import (
	"testing"

	"github.com/acoshift/grokwork/internal/ghpr"
)

var githubImagePNG = []byte{
	0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a, 0x00, 0x00, 0x00, 0x0d,
	0x49, 0x48, 0x44, 0x52, 0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01,
	0x08, 0x06, 0x00, 0x00, 0x00, 0x1f, 0x15, 0xc4, 0x89, 0x00, 0x00, 0x00,
	0x0a, 0x49, 0x44, 0x41, 0x54, 0x78, 0x9c, 0x63, 0x00, 0x01, 0x00, 0x00,
	0x05, 0x00, 0x01, 0x0d, 0x0a, 0x2d, 0xb4, 0x00, 0x00, 0x00, 0x00, 0x49,
	0x45, 0x4e, 0x44, 0xae, 0x42, 0x60, 0x82,
}

func TestGitHubImageURLAllowed(t *testing.T) {
	ok := []string{
		"https://github.com/user-attachments/assets/aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee",
		"https://github.com/user-attachments/assets/abcd/",
		"https://www.github.com/user-attachments/assets/abcd",
		"https://github.com/user-attachments/files/12345/shot.png",
		"https://user-images.githubusercontent.com/1/aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee.png",
		"https://private-user-images.githubusercontent.com/1/x.png?jwt=abc",
		"https://objects.githubusercontent.com/github-production-user-asset-6210df/1/2",
		"https://github-production-user-asset-6210df.s3.amazonaws.com/110723939/636911705-c44c50cd.png",
		"https://github-production-user-asset-6210df.s3.us-east-1.amazonaws.com/1/x.png?X-Amz-Algorithm=AWS4-HMAC-SHA256",
	}
	for _, u := range ok {
		if !ghpr.UserAssetURLAllowed(u) {
			t.Fatalf("allowed: %s", u)
		}
	}
	deny := []string{
		"",
		"http://github.com/user-attachments/assets/abcd",
		"https://github.com/acme/app/raw/main/secret.env",
		"https://github.com/acme/app/archive/refs/heads/main.zip",
		"https://github.com/user-attachments/assets/../secrets",
		"https://github.com/user-attachments/assets/abcd/extra",
		"https://github.com/user-attachments/files/12345/notes.txt",
		"https://github.com:8443/user-attachments/assets/abcd",
		"https://evil.com/user-attachments/assets/abcd",
		"https://camo.githubusercontent.com/abc",
		"https://raw.githubusercontent.com/acme/app/main/a.png",
		"https://169.254.169.254/latest/meta-data",
		"https://user:pass@github.com/user-attachments/assets/abcd",
		"https://evil-bucket.s3.amazonaws.com/secret.png",
		"https://github-production-release-asset-6210df.s3.amazonaws.com/1/x.png",
		"https://github-production-user-asset-6210df.s3.amazonaws.com.evil.com/x.png",
		"https://github-production-user-asset-NOTHEX.s3.amazonaws.com/x.png",
	}
	for _, u := range deny {
		if ghpr.UserAssetURLAllowed(u) {
			t.Fatalf("denied: %s", u)
		}
	}
}
