package openai

import (
	"encoding/json"
	"testing"

	"github.com/LiuBodong/cappi/internal/ai"
)

func TestToMessagesKeepsUserImages(t *testing.T) {
	req := ai.Request{Messages: []ai.Message{{
		Role: ai.RoleUser,
		Content: []ai.Block{
			{Type: ai.BlockText, Text: "look"},
			{Type: ai.BlockImage, Image: &ai.Image{MIMEType: "image/png", Data: "aGVsbG8="}},
		},
	}}}
	msgs := toMessages(req, Config{})
	if len(msgs) != 1 {
		t.Fatalf("messages = %d", len(msgs))
	}
	raw, err := json.Marshal(msgs[0])
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Role    string `json:"role"`
		Content []struct {
			Type     string `json:"type"`
			Text     string `json:"text"`
			ImageURL struct {
				URL string `json:"url"`
			} `json:"image_url"`
		} `json:"content"`
	}
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if got.Role != "user" || len(got.Content) != 2 {
		t.Fatalf("message = %s", raw)
	}
	if got.Content[0].Type != "text" || got.Content[0].Text != "look" {
		t.Fatalf("text part = %+v", got.Content[0])
	}
	if got.Content[1].Type != "image_url" || got.Content[1].ImageURL.URL != "data:image/png;base64,aGVsbG8=" {
		t.Fatalf("image part = %+v", got.Content[1])
	}
}

func TestToMessagesKeepsImageOnlyUserMessage(t *testing.T) {
	req := ai.Request{Messages: []ai.Message{{
		Role:    ai.RoleUser,
		Content: []ai.Block{{Type: ai.BlockImage, Image: &ai.Image{MIMEType: "image/png", Data: "aGVsbG8="}}},
	}}}
	msgs := toMessages(req, Config{})
	raw, err := json.Marshal(msgs[0])
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Content []map[string]any `json:"content"`
	}
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Content) != 1 || got.Content[0]["type"] != "image_url" {
		t.Fatalf("message = %s", raw)
	}
}
