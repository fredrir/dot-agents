package llm_test

import (
	"encoding/base64"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/fredrir/dot-agents/internal/llm"
)

var png = []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR")

func TestImagePartEncodesDataURL(t *testing.T) {
	part := llm.ImagePart("cat.png", "image/png", png)
	require.Equal(t, llm.PartImage, part.Kind)
	require.Equal(t, "cat.png", part.Name)
	require.Equal(t, "image/png", part.MIMEType)
	require.Equal(t, "data:image/png;base64,"+base64.StdEncoding.EncodeToString(png), part.Text)
}

func TestImagePartSniffsMIMEType(t *testing.T) {
	part := llm.ImagePart("cat.png", "", png)
	require.Equal(t, "image/png", part.MIMEType)
	require.Equal(t, "data:image/png;base64,"+base64.StdEncoding.EncodeToString(png), part.Text)
}

func TestImageURLPart(t *testing.T) {
	part := llm.ImageURLPart("cat.png", "https://example.com/cat.png")
	require.Equal(t, llm.PartImage, part.Kind)
	require.Equal(t, "cat.png", part.Name)
	require.Equal(t, "https://example.com/cat.png", part.Text)
	require.Empty(t, part.MIMEType)
}

func TestUserContentKeepsPartOrder(t *testing.T) {
	first := llm.Part{Kind: llm.PartText, Text: "before"}
	image := llm.ImagePart("cat.png", "image/png", png)
	last := llm.Part{Kind: llm.PartText, Text: "after"}
	message := llm.UserContent(llm.OriginTyped, "lead", first, image, last)
	require.Equal(t, llm.RoleUser, message.Role)
	require.Equal(t, llm.OriginTyped, message.Origin)
	require.Equal(t, "lead", message.Sender)
	require.Equal(t, []llm.Part{first, image, last}, message.Parts)
}

func TestMessageTextIgnoresImages(t *testing.T) {
	message := llm.UserContent(llm.OriginTyped, "",
		llm.Part{Kind: llm.PartText, Text: "what is this?"},
		llm.ImagePart("cat.png", "image/png", png),
		llm.ImageURLPart("dog.jpg", "https://example.com/dog.jpg"),
		llm.Part{Kind: llm.PartText, Text: "thanks"},
	)
	require.Equal(t, "what is this?\nthanks", message.Text())
	require.Equal(t, "", llm.UserContent(llm.OriginTyped, "", llm.ImagePart("cat.png", "image/png", png)).Text())
}

func TestTextOnlyMessageJSONUnchanged(t *testing.T) {
	body, err := json.Marshal(llm.UserText(llm.OriginTyped, "", "hi"))
	require.NoError(t, err)
	require.JSONEq(t, `{"role":"user","parts":[{"kind":"text","text":"hi"}]}`, string(body))
}

func TestMessageJSONRoundTripKeepsImage(t *testing.T) {
	original := llm.UserContent(llm.OriginTask, "lead",
		llm.Part{Kind: llm.PartText, Text: "look"},
		llm.ImagePart("cat.png", "image/png", png),
		llm.ImageURLPart("dog.jpg", "https://example.com/dog.jpg"),
	)
	body, err := json.Marshal(original)
	require.NoError(t, err)
	require.Contains(t, string(body), `"mimeType":"image/png"`)
	var restored llm.Message
	require.NoError(t, json.Unmarshal(body, &restored))
	require.Equal(t, original, restored)
	require.Equal(t, "look", restored.Text())
}
