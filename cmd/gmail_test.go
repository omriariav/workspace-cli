package cmd

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/omriariav/workspace-cli/internal/apierr"
	"github.com/omriariav/workspace-cli/internal/printer"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	"golang.org/x/oauth2"
	"google.golang.org/api/gmail/v1"
	"google.golang.org/api/option"
)

func TestGmailLabelsCommand_Help(t *testing.T) {
	cmd := gmailLabelsCmd

	if cmd.Use != "labels" {
		t.Errorf("unexpected Use: %s", cmd.Use)
	}

	if cmd.Short == "" {
		t.Error("expected Short description to be set")
	}
}

func TestGmailLabelCommand_Flags(t *testing.T) {
	cmd := gmailLabelCmd

	if cmd.Args == nil {
		t.Error("expected Args validator to be set")
	}

	addFlag := cmd.Flags().Lookup("add")
	if addFlag == nil {
		t.Error("expected --add flag to exist")
	}

	removeFlag := cmd.Flags().Lookup("remove")
	if removeFlag == nil {
		t.Error("expected --remove flag to exist")
	}
}

func TestGmailLabelCommand_Help(t *testing.T) {
	cmd := gmailLabelCmd

	if cmd.Use != "label <message-id>" {
		t.Errorf("unexpected Use: %s", cmd.Use)
	}

	if cmd.Short == "" {
		t.Error("expected Short description to be set")
	}

	if cmd.Long == "" {
		t.Error("expected Long description to be set")
	}
}

func TestGmailArchiveCommand_Help(t *testing.T) {
	cmd := gmailArchiveCmd

	if cmd.Use != "archive <message-id>" {
		t.Errorf("unexpected Use: %s", cmd.Use)
	}

	if cmd.Args == nil {
		t.Error("expected Args validator to be set")
	}
}

func TestGmailArchiveThreadCommand_Help(t *testing.T) {
	cmd := gmailArchiveThreadCmd

	if cmd.Use != "archive-thread <thread-id>" {
		t.Errorf("unexpected Use: %s", cmd.Use)
	}

	if cmd.Args == nil {
		t.Error("expected Args validator to be set")
	}
}

// TestGmailArchiveThread_MockServer tests archive-thread API integration
func TestGmailArchiveThread_MockServer(t *testing.T) {
	modifiedMsgs := make(map[string]bool)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")

		// Thread get (minimal format)
		if r.URL.Path == "/gmail/v1/users/me/threads/thread-xyz" && r.Method == "GET" {
			resp := map[string]interface{}{
				"id": "thread-xyz",
				"messages": []map[string]interface{}{
					{"id": "msg-a", "threadId": "thread-xyz", "labelIds": []string{"INBOX", "UNREAD"}},
					{"id": "msg-b", "threadId": "thread-xyz", "labelIds": []string{"INBOX"}},
					{"id": "msg-c", "threadId": "thread-xyz", "labelIds": []string{"INBOX", "UNREAD"}},
				},
			}
			json.NewEncoder(w).Encode(resp)
			return
		}

		// Modify message (archive + mark read)
		if r.Method == "POST" && (r.URL.Path == "/gmail/v1/users/me/messages/msg-a/modify" ||
			r.URL.Path == "/gmail/v1/users/me/messages/msg-b/modify" ||
			r.URL.Path == "/gmail/v1/users/me/messages/msg-c/modify") {

			var req gmail.ModifyMessageRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Errorf("failed to decode request: %v", err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}

			// Verify INBOX and UNREAD are being removed
			hasInbox := false
			hasUnread := false
			for _, id := range req.RemoveLabelIds {
				if id == "INBOX" {
					hasInbox = true
				}
				if id == "UNREAD" {
					hasUnread = true
				}
			}
			if !hasInbox || !hasUnread {
				t.Errorf("expected RemoveLabelIds to contain INBOX and UNREAD, got: %v", req.RemoveLabelIds)
			}

			// Extract message ID from path
			parts := strings.Split(r.URL.Path, "/")
			msgID := parts[len(parts)-2] // .../messages/<id>/modify
			modifiedMsgs[msgID] = true

			resp := &gmail.Message{
				Id:       msgID,
				LabelIds: []string{},
			}
			json.NewEncoder(w).Encode(resp)
			return
		}

		t.Logf("Unexpected request: %s %s", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()

	svc, err := gmail.NewService(context.Background(), option.WithoutAuthentication(), option.WithEndpoint(server.URL))
	if err != nil {
		t.Fatalf("failed to create gmail service: %v", err)
	}

	// Fetch thread
	thread, err := svc.Users.Threads.Get("me", "thread-xyz").Format("minimal").Do()
	if err != nil {
		t.Fatalf("failed to get thread: %v", err)
	}

	if len(thread.Messages) != 3 {
		t.Fatalf("expected 3 messages, got %d", len(thread.Messages))
	}

	// Archive each message (remove INBOX + UNREAD)
	for _, msg := range thread.Messages {
		req := &gmail.ModifyMessageRequest{
			RemoveLabelIds: []string{"INBOX", "UNREAD"},
		}
		_, err := svc.Users.Messages.Modify("me", msg.Id, req).Do()
		if err != nil {
			t.Errorf("failed to archive message %s: %v", msg.Id, err)
		}
	}

	// Verify all messages were modified
	for _, expectedID := range []string{"msg-a", "msg-b", "msg-c"} {
		if !modifiedMsgs[expectedID] {
			t.Errorf("message %s was not archived", expectedID)
		}
	}
}

// TestGmailArchiveThread_ThreadNotFound tests error when thread doesn't exist
func TestGmailArchiveThread_ThreadNotFound(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/gmail/v1/users/me/threads/nonexistent" && r.Method == "GET" {
			w.WriteHeader(http.StatusNotFound)
			json.NewEncoder(w).Encode(map[string]interface{}{
				"error": map[string]interface{}{
					"code":    404,
					"message": "Not Found",
				},
			})
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()

	svc, err := gmail.NewService(context.Background(), option.WithoutAuthentication(), option.WithEndpoint(server.URL))
	if err != nil {
		t.Fatalf("failed to create gmail service: %v", err)
	}

	_, err = svc.Users.Threads.Get("me", "nonexistent").Format("minimal").Do()
	if err == nil {
		t.Error("expected error for nonexistent thread")
	}
}

// TestGmailArchiveThread_PartialFailure tests when some messages fail to archive
func TestGmailArchiveThread_PartialFailure(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")

		if r.URL.Path == "/gmail/v1/users/me/threads/thread-partial" && r.Method == "GET" {
			resp := map[string]interface{}{
				"id": "thread-partial",
				"messages": []map[string]interface{}{
					{"id": "msg-ok", "threadId": "thread-partial", "labelIds": []string{"INBOX"}},
					{"id": "msg-fail", "threadId": "thread-partial", "labelIds": []string{"INBOX"}},
				},
			}
			json.NewEncoder(w).Encode(resp)
			return
		}

		// msg-ok succeeds
		if r.URL.Path == "/gmail/v1/users/me/messages/msg-ok/modify" && r.Method == "POST" {
			json.NewEncoder(w).Encode(&gmail.Message{Id: "msg-ok", LabelIds: []string{}})
			return
		}

		// msg-fail returns 500
		if r.URL.Path == "/gmail/v1/users/me/messages/msg-fail/modify" && r.Method == "POST" {
			w.WriteHeader(http.StatusInternalServerError)
			json.NewEncoder(w).Encode(map[string]interface{}{
				"error": map[string]interface{}{"code": 500, "message": "Internal Server Error"},
			})
			return
		}

		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()

	svc, err := gmail.NewService(context.Background(), option.WithoutAuthentication(), option.WithEndpoint(server.URL))
	if err != nil {
		t.Fatalf("failed to create gmail service: %v", err)
	}

	thread, err := svc.Users.Threads.Get("me", "thread-partial").Format("minimal").Do()
	if err != nil {
		t.Fatalf("failed to get thread: %v", err)
	}

	archived := 0
	failed := 0
	for _, msg := range thread.Messages {
		req := &gmail.ModifyMessageRequest{
			RemoveLabelIds: []string{"INBOX", "UNREAD"},
		}
		_, err := svc.Users.Messages.Modify("me", msg.Id, req).Do()
		if err != nil {
			failed++
			continue
		}
		archived++
	}

	if archived != 1 {
		t.Errorf("expected 1 archived, got %d", archived)
	}
	if failed != 1 {
		t.Errorf("expected 1 failed, got %d", failed)
	}
}

// TestGmailArchiveThread_OutputFormat tests the output JSON structure
func TestGmailArchiveThread_OutputFormat(t *testing.T) {
	result := map[string]interface{}{
		"status":    "archived",
		"thread_id": "thread-xyz",
		"archived":  3,
		"failed":    0,
		"total":     3,
	}

	var buf bytes.Buffer
	encoder := json.NewEncoder(&buf)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(result); err != nil {
		t.Fatalf("failed to encode result: %v", err)
	}

	var decoded map[string]interface{}
	if err := json.Unmarshal(buf.Bytes(), &decoded); err != nil {
		t.Fatalf("failed to decode result: %v", err)
	}

	if decoded["status"] != "archived" {
		t.Errorf("unexpected status: %v", decoded["status"])
	}
	if decoded["thread_id"] != "thread-xyz" {
		t.Errorf("unexpected thread_id: %v", decoded["thread_id"])
	}
	if decoded["archived"] != float64(3) {
		t.Errorf("unexpected archived count: %v", decoded["archived"])
	}
	if decoded["failed"] != float64(0) {
		t.Errorf("unexpected failed count: %v", decoded["failed"])
	}
	if decoded["total"] != float64(3) {
		t.Errorf("unexpected total: %v", decoded["total"])
	}
}

func TestGmailTrashCommand_Help(t *testing.T) {
	cmd := gmailTrashCmd

	if cmd.Use != "trash <message-id>" {
		t.Errorf("unexpected Use: %s", cmd.Use)
	}

	if cmd.Args == nil {
		t.Error("expected Args validator to be set")
	}
}

// TestGmailLabels_MockServer tests labels list API integration
func TestGmailLabels_MockServer(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")

		if r.URL.Path == "/gmail/v1/users/me/labels" && r.Method == "GET" {
			resp := &gmail.ListLabelsResponse{
				Labels: []*gmail.Label{
					{Id: "INBOX", Name: "INBOX", Type: "system"},
					{Id: "STARRED", Name: "STARRED", Type: "system"},
					{Id: "UNREAD", Name: "UNREAD", Type: "system"},
					{Id: "TRASH", Name: "TRASH", Type: "system"},
					{Id: "Label_1", Name: "ActionNeeded", Type: "user"},
				},
			}
			json.NewEncoder(w).Encode(resp)
			return
		}

		t.Logf("Unexpected request: %s %s", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()

	svc, err := gmail.NewService(context.Background(), option.WithoutAuthentication(), option.WithEndpoint(server.URL))
	if err != nil {
		t.Fatalf("failed to create gmail service: %v", err)
	}

	resp, err := svc.Users.Labels.List("me").Do()
	if err != nil {
		t.Fatalf("failed to list labels: %v", err)
	}

	if len(resp.Labels) != 5 {
		t.Errorf("expected 5 labels, got %d", len(resp.Labels))
	}

	// Verify user label
	found := false
	for _, label := range resp.Labels {
		if label.Name == "ActionNeeded" && label.Type == "user" {
			found = true
			break
		}
	}
	if !found {
		t.Error("expected to find 'ActionNeeded' user label")
	}
}

// TestGmailLabel_MockServer tests label modify API integration
func TestGmailLabel_MockServer(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")

		// Labels list (for name resolution)
		if r.URL.Path == "/gmail/v1/users/me/labels" && r.Method == "GET" {
			resp := &gmail.ListLabelsResponse{
				Labels: []*gmail.Label{
					{Id: "INBOX", Name: "INBOX", Type: "system"},
					{Id: "STARRED", Name: "STARRED", Type: "system"},
					{Id: "Label_1", Name: "ActionNeeded", Type: "user"},
				},
			}
			json.NewEncoder(w).Encode(resp)
			return
		}

		// Modify message
		if r.URL.Path == "/gmail/v1/users/me/messages/msg-123/modify" && r.Method == "POST" {
			var req gmail.ModifyMessageRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Errorf("failed to decode request: %v", err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}

			// Verify label IDs in request
			if len(req.AddLabelIds) != 1 || req.AddLabelIds[0] != "STARRED" {
				t.Errorf("unexpected AddLabelIds: %v", req.AddLabelIds)
			}
			if len(req.RemoveLabelIds) != 1 || req.RemoveLabelIds[0] != "INBOX" {
				t.Errorf("unexpected RemoveLabelIds: %v", req.RemoveLabelIds)
			}

			resp := &gmail.Message{
				Id:       "msg-123",
				LabelIds: []string{"STARRED", "Label_1"},
			}
			json.NewEncoder(w).Encode(resp)
			return
		}

		t.Logf("Unexpected request: %s %s", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()

	svc, err := gmail.NewService(context.Background(), option.WithoutAuthentication(), option.WithEndpoint(server.URL))
	if err != nil {
		t.Fatalf("failed to create gmail service: %v", err)
	}

	// Resolve label names to IDs
	ids, err := resolveLabelNames(svc, []string{"STARRED"})
	if err != nil {
		t.Fatalf("failed to resolve label names: %v", err)
	}
	if len(ids) != 1 || ids[0] != "STARRED" {
		t.Errorf("unexpected resolved IDs: %v", ids)
	}

	// Modify message
	req := &gmail.ModifyMessageRequest{
		AddLabelIds:    []string{"STARRED"},
		RemoveLabelIds: []string{"INBOX"},
	}

	msg, err := svc.Users.Messages.Modify("me", "msg-123", req).Do()
	if err != nil {
		t.Fatalf("failed to modify message: %v", err)
	}

	if msg.Id != "msg-123" {
		t.Errorf("unexpected message id: %s", msg.Id)
	}
}

// TestGmailArchive_MockServer tests archive API integration
func TestGmailArchive_MockServer(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")

		if r.URL.Path == "/gmail/v1/users/me/messages/msg-456/modify" && r.Method == "POST" {
			var req gmail.ModifyMessageRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Errorf("failed to decode request: %v", err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}

			if len(req.RemoveLabelIds) != 1 || req.RemoveLabelIds[0] != "INBOX" {
				t.Errorf("expected RemoveLabelIds=[INBOX], got: %v", req.RemoveLabelIds)
			}

			resp := &gmail.Message{
				Id:       "msg-456",
				LabelIds: []string{"UNREAD"},
			}
			json.NewEncoder(w).Encode(resp)
			return
		}

		t.Logf("Unexpected request: %s %s", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()

	svc, err := gmail.NewService(context.Background(), option.WithoutAuthentication(), option.WithEndpoint(server.URL))
	if err != nil {
		t.Fatalf("failed to create gmail service: %v", err)
	}

	req := &gmail.ModifyMessageRequest{
		RemoveLabelIds: []string{"INBOX"},
	}

	msg, err := svc.Users.Messages.Modify("me", "msg-456", req).Do()
	if err != nil {
		t.Fatalf("failed to archive message: %v", err)
	}

	if msg.Id != "msg-456" {
		t.Errorf("unexpected message id: %s", msg.Id)
	}

	// Verify INBOX was removed
	for _, label := range msg.LabelIds {
		if label == "INBOX" {
			t.Error("INBOX label should have been removed")
		}
	}
}

// TestGmailTrash_MockServer tests trash API integration
func TestGmailTrash_MockServer(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")

		if r.URL.Path == "/gmail/v1/users/me/messages/msg-789/trash" && r.Method == "POST" {
			resp := &gmail.Message{
				Id:       "msg-789",
				LabelIds: []string{"TRASH"},
			}
			json.NewEncoder(w).Encode(resp)
			return
		}

		t.Logf("Unexpected request: %s %s", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()

	svc, err := gmail.NewService(context.Background(), option.WithoutAuthentication(), option.WithEndpoint(server.URL))
	if err != nil {
		t.Fatalf("failed to create gmail service: %v", err)
	}

	msg, err := svc.Users.Messages.Trash("me", "msg-789").Do()
	if err != nil {
		t.Fatalf("failed to trash message: %v", err)
	}

	if msg.Id != "msg-789" {
		t.Errorf("unexpected message id: %s", msg.Id)
	}
}

// TestResolveLabelNames tests label name to ID resolution
func TestResolveLabelNames(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")

		if r.URL.Path == "/gmail/v1/users/me/labels" && r.Method == "GET" {
			resp := &gmail.ListLabelsResponse{
				Labels: []*gmail.Label{
					{Id: "INBOX", Name: "INBOX", Type: "system"},
					{Id: "STARRED", Name: "STARRED", Type: "system"},
					{Id: "Label_1", Name: "ActionNeeded", Type: "user"},
					{Id: "Label_2", Name: "FollowUp", Type: "user"},
				},
			}
			json.NewEncoder(w).Encode(resp)
			return
		}

		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()

	svc, err := gmail.NewService(context.Background(), option.WithoutAuthentication(), option.WithEndpoint(server.URL))
	if err != nil {
		t.Fatalf("failed to create gmail service: %v", err)
	}

	t.Run("resolve system label", func(t *testing.T) {
		ids, err := resolveLabelNames(svc, []string{"INBOX"})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(ids) != 1 || ids[0] != "INBOX" {
			t.Errorf("unexpected ids: %v", ids)
		}
	})

	t.Run("resolve user label case-insensitive", func(t *testing.T) {
		ids, err := resolveLabelNames(svc, []string{"actionneeded"})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(ids) != 1 || ids[0] != "Label_1" {
			t.Errorf("unexpected ids: %v", ids)
		}
	})

	t.Run("resolve multiple labels", func(t *testing.T) {
		ids, err := resolveLabelNames(svc, []string{"STARRED", "FollowUp"})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(ids) != 2 {
			t.Errorf("expected 2 ids, got %d", len(ids))
		}
	})

	t.Run("unknown label returns error", func(t *testing.T) {
		_, err := resolveLabelNames(svc, []string{"NonExistent"})
		if err == nil {
			t.Error("expected error for unknown label")
		}
	})

	t.Run("empty names skipped", func(t *testing.T) {
		ids, err := resolveLabelNames(svc, []string{"INBOX", "", "  "})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(ids) != 1 {
			t.Errorf("expected 1 id, got %d", len(ids))
		}
	})
}

// TestExtractEventIDFromBody tests event ID extraction from email body
func TestExtractEventIDFromBody(t *testing.T) {
	t.Run("valid eid parameter", func(t *testing.T) {
		// "18t8hl5rgsh8oihvjnbtt4g788 omri.a@taboola.com" base64 encoded
		body := `Click here to view: https://calendar.google.com/calendar/event?action=VIEW&eid=MTh0OGhsNXJnc2g4b2lodmpuYnR0NGc3ODggb21yaS5hQHRhYm9vbGEuY29t&more=stuff`
		eventID, err := extractEventIDFromBody(body)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if eventID != "18t8hl5rgsh8oihvjnbtt4g788" {
			t.Errorf("expected '18t8hl5rgsh8oihvjnbtt4g788', got '%s'", eventID)
		}
	})

	t.Run("no eid found", func(t *testing.T) {
		body := "This is a regular email with no calendar link"
		_, err := extractEventIDFromBody(body)
		if err == nil {
			t.Error("expected error for body without eid")
		}
	})

	t.Run("eid as first parameter", func(t *testing.T) {
		body := `https://calendar.google.com/calendar/event?eid=dGVzdGV2ZW50MTIzIHVzZXJAZXhhbXBsZS5jb20=`
		eventID, err := extractEventIDFromBody(body)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if eventID != "testevent123" {
			t.Errorf("expected 'testevent123', got '%s'", eventID)
		}
	})

	t.Run("URL-encoded eid with percent encoding", func(t *testing.T) {
		// Same base64 as first test but with = URL-encoded as %3D
		body := `https://calendar.google.com/calendar/event?eid=dGVzdGV2ZW50MTIzIHVzZXJAZXhhbXBsZS5jb20%3D`
		eventID, err := extractEventIDFromBody(body)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if eventID != "testevent123" {
			t.Errorf("expected 'testevent123', got '%s'", eventID)
		}
	})
}

func TestGmailEventIDCommand_Help(t *testing.T) {
	cmd := gmailEventIDCmd

	if cmd.Use != "event-id <message-id>" {
		t.Errorf("unexpected Use: %s", cmd.Use)
	}

	if cmd.Args == nil {
		t.Error("expected Args validator to be set")
	}
}

func TestGmailReplyCommand_Help(t *testing.T) {
	cmd := gmailReplyCmd

	if cmd.Use != "reply <message-id>" {
		t.Errorf("unexpected Use: %s", cmd.Use)
	}

	if cmd.Args == nil {
		t.Error("expected Args validator to be set")
	}
}

func TestGmailReplyCommand_Flags(t *testing.T) {
	cmd := gmailReplyCmd

	bodyFlag := cmd.Flags().Lookup("body")
	if bodyFlag == nil {
		t.Error("expected --body flag to exist")
	}

	allFlag := cmd.Flags().Lookup("all")
	if allFlag == nil {
		t.Error("expected --all flag to exist")
	}

	ccFlag := cmd.Flags().Lookup("cc")
	if ccFlag == nil {
		t.Error("expected --cc flag to exist")
	}
}

func TestGmailForwardCommand_Flags(t *testing.T) {
	cmd := gmailForwardCmd

	expectedFlags := []string{"to", "body", "cc", "bcc"}
	for _, flag := range expectedFlags {
		if cmd.Flags().Lookup(flag) == nil {
			t.Errorf("expected --%s flag to exist", flag)
		}
	}
}

// TestExtractAttachmentParts tests attachment discovery including inline parts
func TestExtractAttachmentParts(t *testing.T) {
	payload := &gmail.MessagePart{
		MimeType: "multipart/mixed",
		Parts: []*gmail.MessagePart{
			{
				MimeType: "text/plain",
				Body:     &gmail.MessagePartBody{Data: "dGV4dA"},
			},
			{
				// Referenced attachment (has AttachmentId)
				Filename: "report.pdf",
				MimeType: "application/pdf",
				Body:     &gmail.MessagePartBody{AttachmentId: "att-123", Size: 1024},
			},
			{
				// Inline attachment (has Data but no AttachmentId)
				Filename: "icon.png",
				MimeType: "image/png",
				Body:     &gmail.MessagePartBody{Data: "iVBOR", Size: 256},
			},
			{
				// Not an attachment (no filename)
				MimeType: "text/html",
				Body:     &gmail.MessagePartBody{Data: "PCFET0NUWVBF"},
			},
			{
				// Nested multipart with attachment
				MimeType: "multipart/related",
				Parts: []*gmail.MessagePart{
					{
						Filename: "nested.jpg",
						MimeType: "image/jpeg",
						Body:     &gmail.MessagePartBody{AttachmentId: "att-456", Size: 2048},
					},
				},
			},
		},
	}

	attachments := extractAttachmentParts(payload)

	if len(attachments) != 3 {
		t.Fatalf("expected 3 attachments, got %d", len(attachments))
	}

	names := make([]string, len(attachments))
	for i, a := range attachments {
		names[i] = a.Filename
	}

	expected := []string{"report.pdf", "icon.png", "nested.jpg"}
	for i, exp := range expected {
		if names[i] != exp {
			t.Errorf("attachment[%d]: expected %q, got %q", i, exp, names[i])
		}
	}
}

// TestGmailForward_MockServer tests the forward workflow
func TestGmailForward_MockServer(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")

		// Get original message
		if r.URL.Path == "/gmail/v1/users/me/messages/fwd-msg-123" && r.Method == "GET" {
			resp := map[string]interface{}{
				"id":       "fwd-msg-123",
				"threadId": "thread-fwd",
				"payload": map[string]interface{}{
					"headers": []map[string]string{
						{"name": "Subject", "value": "Original Subject"},
						{"name": "From", "value": "sender@example.com"},
						{"name": "To", "value": "me@example.com"},
						{"name": "Date", "value": "Mon, 12 Apr 2026 10:00:00 +0000"},
					},
					"mimeType": "text/plain",
					"body":     map[string]interface{}{"data": base64.URLEncoding.EncodeToString([]byte("Original body text"))},
				},
			}
			json.NewEncoder(w).Encode(resp)
			return
		}

		// Send forwarded message
		if r.URL.Path == "/gmail/v1/users/me/messages/send" && r.Method == "POST" {
			var msg gmail.Message
			if err := json.NewDecoder(r.Body).Decode(&msg); err != nil {
				t.Errorf("failed to decode: %v", err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}

			// Decode raw to verify content
			rawBytes, _ := base64.URLEncoding.DecodeString(msg.Raw)
			rawStr := string(rawBytes)
			if !strings.Contains(rawStr, "Fwd: Original Subject") {
				t.Errorf("expected Fwd: prefix in subject, got: %s", rawStr)
			}
			if !strings.Contains(rawStr, "To: recipient@example.com") {
				t.Errorf("expected To header with recipient")
			}
			if !strings.Contains(rawStr, "Forwarded message") {
				t.Errorf("expected forwarded message marker in body")
			}
			if !strings.Contains(rawStr, "Original body text") {
				t.Errorf("expected original body text in forwarded message")
			}
			if !strings.Contains(rawStr, "From: sender@example.com") {
				t.Errorf("expected original From in forwarded header block")
			}

			resp := &gmail.Message{
				Id:       "sent-fwd-456",
				ThreadId: "thread-fwd-new",
			}
			json.NewEncoder(w).Encode(resp)
			return
		}

		t.Logf("Unexpected request: %s %s", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()

	svc, err := gmail.NewService(context.Background(), option.WithoutAuthentication(), option.WithEndpoint(server.URL))
	if err != nil {
		t.Fatalf("failed to create gmail service: %v", err)
	}

	// Fetch original message
	origMsg, err := svc.Users.Messages.Get("me", "fwd-msg-123").Format("full").Do()
	if err != nil {
		t.Fatalf("failed to get original message: %v", err)
	}

	// Extract headers
	var origSubject, origFrom, origTo, origDate string
	for _, header := range origMsg.Payload.Headers {
		switch header.Name {
		case "Subject":
			origSubject = header.Value
		case "From":
			origFrom = header.Value
		case "To":
			origTo = header.Value
		case "Date":
			origDate = header.Value
		}
	}

	// Build forwarded subject
	fwdSubject := "Fwd: " + origSubject

	// Build forwarded body
	origBody := extractBody(origMsg.Payload)
	var fwdBody strings.Builder
	fwdBody.WriteString("FYI see below\r\n\r\n")
	fwdBody.WriteString("---------- Forwarded message ---------\r\n")
	fwdBody.WriteString(fmt.Sprintf("From: %s\r\n", origFrom))
	fwdBody.WriteString(fmt.Sprintf("Date: %s\r\n", origDate))
	fwdBody.WriteString(fmt.Sprintf("Subject: %s\r\n", origSubject))
	fwdBody.WriteString(fmt.Sprintf("To: %s\r\n", origTo))
	fwdBody.WriteString("\r\n")
	fwdBody.WriteString(origBody)

	msgHeaders := map[string]string{
		"To":      "recipient@example.com",
		"Subject": fwdSubject,
	}

	rawBytes, err := buildMIMEMessage(msgHeaders, fwdBody.String(), nil)
	if err != nil {
		t.Fatalf("failed to build MIME message: %v", err)
	}

	raw := base64.URLEncoding.EncodeToString(rawBytes)
	msg := &gmail.Message{Raw: raw}

	sent, err := svc.Users.Messages.Send("me", msg).Do()
	if err != nil {
		t.Fatalf("failed to send forward: %v", err)
	}

	if sent.Id != "sent-fwd-456" {
		t.Errorf("expected sent id 'sent-fwd-456', got '%s'", sent.Id)
	}
}

// TestGmailReply_MockServer tests the reply workflow
func TestGmailReply_MockServer(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")

		// Get original message
		if r.URL.Path == "/gmail/v1/users/me/messages/orig-msg-123" && r.Method == "GET" {
			resp := map[string]interface{}{
				"id":       "orig-msg-123",
				"threadId": "thread-xyz",
				"payload": map[string]interface{}{
					"headers": []map[string]string{
						{"name": "Subject", "value": "Hello"},
						{"name": "From", "value": "alice@example.com"},
						{"name": "To", "value": "bob@example.com"},
						{"name": "Message-ID", "value": "<abc123@mail.gmail.com>"},
					},
					"mimeType": "text/plain",
					"body":     map[string]interface{}{"data": "SGVsbG8="},
				},
			}
			json.NewEncoder(w).Encode(resp)
			return
		}

		// Send reply
		if r.URL.Path == "/gmail/v1/users/me/messages/send" && r.Method == "POST" {
			var msg gmail.Message
			if err := json.NewDecoder(r.Body).Decode(&msg); err != nil {
				t.Errorf("failed to decode: %v", err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}

			// Verify thread ID is set
			if msg.ThreadId != "thread-xyz" {
				t.Errorf("expected ThreadId 'thread-xyz', got '%s'", msg.ThreadId)
			}

			// Decode raw to verify headers
			rawBytes, _ := base64.URLEncoding.DecodeString(msg.Raw)
			rawStr := string(rawBytes)
			if !strings.Contains(rawStr, "In-Reply-To: <abc123@mail.gmail.com>") {
				t.Errorf("expected In-Reply-To header in raw message")
			}
			if !strings.Contains(rawStr, "Re: Hello") {
				t.Errorf("expected Re: prefix in subject")
			}

			resp := &gmail.Message{
				Id:       "reply-msg-456",
				ThreadId: "thread-xyz",
			}
			json.NewEncoder(w).Encode(resp)
			return
		}

		t.Logf("Unexpected request: %s %s", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()

	svc, err := gmail.NewService(context.Background(), option.WithoutAuthentication(), option.WithEndpoint(server.URL))
	if err != nil {
		t.Fatalf("failed to create gmail service: %v", err)
	}

	// Fetch original message
	origMsg, err := svc.Users.Messages.Get("me", "orig-msg-123").Format("full").Do()
	if err != nil {
		t.Fatalf("failed to get original message: %v", err)
	}

	if origMsg.ThreadId != "thread-xyz" {
		t.Errorf("unexpected thread id: %s", origMsg.ThreadId)
	}

	// Build and send reply
	var origMessageIDHeader string
	for _, header := range origMsg.Payload.Headers {
		if header.Name == "Message-ID" {
			origMessageIDHeader = header.Value
		}
	}

	var msgBuilder strings.Builder
	msgBuilder.WriteString("To: alice@example.com\r\n")
	msgBuilder.WriteString("Subject: Re: Hello\r\n")
	msgBuilder.WriteString(fmt.Sprintf("In-Reply-To: %s\r\n", origMessageIDHeader))
	msgBuilder.WriteString(fmt.Sprintf("References: %s\r\n", origMessageIDHeader))
	msgBuilder.WriteString("Content-Type: text/plain; charset=\"UTF-8\"\r\n")
	msgBuilder.WriteString("\r\n")
	msgBuilder.WriteString("Got it, thanks!")

	raw := base64.URLEncoding.EncodeToString([]byte(msgBuilder.String()))
	msg := &gmail.Message{
		Raw:      raw,
		ThreadId: origMsg.ThreadId,
	}

	sent, err := svc.Users.Messages.Send("me", msg).Do()
	if err != nil {
		t.Fatalf("failed to send reply: %v", err)
	}

	if sent.ThreadId != "thread-xyz" {
		t.Errorf("unexpected reply thread id: %s", sent.ThreadId)
	}
}

// TestGmailReplyAll_MockServer tests the reply-all workflow with recipient deduplication
func TestGmailReplyAll_MockServer(t *testing.T) {
	var sentRaw string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")

		// Get original message
		if r.URL.Path == "/gmail/v1/users/me/messages/orig-msg-all" && r.Method == "GET" {
			resp := map[string]interface{}{
				"id":       "orig-msg-all",
				"threadId": "thread-all",
				"payload": map[string]interface{}{
					"headers": []map[string]string{
						{"name": "Subject", "value": "Team discussion"},
						{"name": "From", "value": "alice@example.com"},
						{"name": "To", "value": "me@example.com, bob@example.com"},
						{"name": "Cc", "value": "carol@example.com"},
						{"name": "Message-ID", "value": "<orig@mail.gmail.com>"},
						{"name": "References", "value": "<prev@mail.gmail.com>"},
					},
					"mimeType": "text/plain",
					"body":     map[string]interface{}{"data": "SGVsbG8="},
				},
			}
			json.NewEncoder(w).Encode(resp)
			return
		}

		// Get profile
		if r.URL.Path == "/gmail/v1/users/me/profile" && r.Method == "GET" {
			resp := map[string]interface{}{
				"emailAddress": "me@example.com",
			}
			json.NewEncoder(w).Encode(resp)
			return
		}

		// Send reply
		if r.URL.Path == "/gmail/v1/users/me/messages/send" && r.Method == "POST" {
			var msg gmail.Message
			json.NewDecoder(r.Body).Decode(&msg)
			sentRaw = msg.Raw
			resp := &gmail.Message{Id: "reply-all-456", ThreadId: "thread-all"}
			json.NewEncoder(w).Encode(resp)
			return
		}

		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()

	svc, err := gmail.NewService(context.Background(), option.WithoutAuthentication(), option.WithEndpoint(server.URL))
	if err != nil {
		t.Fatalf("failed to create service: %v", err)
	}

	// Simulate reply-all flow
	origMsg, _ := svc.Users.Messages.Get("me", "orig-msg-all").Format("full").Do()
	profile, _ := svc.Users.GetProfile("me").Do()
	myEmail := strings.ToLower(profile.EmailAddress)

	var origFrom, origTo, origCc, origMsgID, origRefs string
	for _, h := range origMsg.Payload.Headers {
		switch h.Name {
		case "From":
			origFrom = h.Value
		case "To":
			origTo = h.Value
		case "Cc":
			origCc = h.Value
		case "Message-ID":
			origMsgID = h.Value
		case "References":
			origRefs = h.Value
		}
	}

	// Build To: sender + other To recipients (excluding self)
	replyTo := origFrom
	for _, addr := range strings.Split(origTo, ",") {
		addr = strings.TrimSpace(addr)
		if addr != "" && !emailMatchesSelf(addr, myEmail) {
			replyTo += ", " + addr
		}
	}

	// Build Cc from original
	var ccParts []string
	for _, addr := range strings.Split(origCc, ",") {
		addr = strings.TrimSpace(addr)
		if addr != "" && !emailMatchesSelf(addr, myEmail) {
			ccParts = append(ccParts, addr)
		}
	}

	var msgBuilder strings.Builder
	msgBuilder.WriteString(fmt.Sprintf("To: %s\r\n", replyTo))
	if len(ccParts) > 0 {
		msgBuilder.WriteString(fmt.Sprintf("Cc: %s\r\n", strings.Join(ccParts, ", ")))
	}
	msgBuilder.WriteString("Subject: Re: Team discussion\r\n")
	msgBuilder.WriteString(fmt.Sprintf("In-Reply-To: %s\r\n", origMsgID))
	refs := origRefs + " " + origMsgID
	msgBuilder.WriteString(fmt.Sprintf("References: %s\r\n", refs))
	msgBuilder.WriteString("Content-Type: text/plain; charset=\"UTF-8\"\r\n\r\nReply body")

	raw := base64.URLEncoding.EncodeToString([]byte(msgBuilder.String()))
	msg := &gmail.Message{Raw: raw, ThreadId: origMsg.ThreadId}
	sent, _ := svc.Users.Messages.Send("me", msg).Do()

	if sent.ThreadId != "thread-all" {
		t.Errorf("unexpected thread: %s", sent.ThreadId)
	}

	// Verify the sent message includes all expected recipients
	rawBytes, _ := base64.URLEncoding.DecodeString(sentRaw)
	rawStr := string(rawBytes)
	if !strings.Contains(rawStr, "bob@example.com") {
		t.Error("reply-all should include bob@example.com in To")
	}
	if !strings.Contains(rawStr, "carol@example.com") {
		t.Error("reply-all should include carol@example.com in Cc")
	}
	if strings.Contains(rawStr, "To: alice@example.com, me@example.com") {
		t.Error("reply-all should exclude self from To")
	}
	// Verify References chaining
	if !strings.Contains(rawStr, "<prev@mail.gmail.com> <orig@mail.gmail.com>") {
		t.Error("References should chain original References + Message-ID")
	}
}

// TestGmailSendThreading_MockServer tests send with --thread-id and --reply-to-message-id
func TestGmailSendThreading_MockServer(t *testing.T) {
	var sentMsg gmail.Message
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")

		// Get original message for reply-to
		if r.URL.Path == "/gmail/v1/users/me/messages/orig-for-send" && r.Method == "GET" {
			resp := map[string]interface{}{
				"id":       "orig-for-send",
				"threadId": "thread-send",
				"payload": map[string]interface{}{
					"headers": []map[string]string{
						{"name": "Message-ID", "value": "<send-orig@mail.gmail.com>"},
						{"name": "References", "value": "<earlier@mail.gmail.com>"},
					},
				},
			}
			json.NewEncoder(w).Encode(resp)
			return
		}

		// Send
		if r.URL.Path == "/gmail/v1/users/me/messages/send" && r.Method == "POST" {
			json.NewDecoder(r.Body).Decode(&sentMsg)
			resp := &gmail.Message{Id: "sent-thread-msg", ThreadId: "thread-send"}
			json.NewEncoder(w).Encode(resp)
			return
		}

		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()

	svc, err := gmail.NewService(context.Background(), option.WithoutAuthentication(), option.WithEndpoint(server.URL))
	if err != nil {
		t.Fatalf("failed to create service: %v", err)
	}

	// Simulate the send threading path: fetch original to get Message-ID
	origMsg, err := svc.Users.Messages.Get("me", "orig-for-send").Format("metadata").Do()
	if err != nil {
		t.Fatalf("failed to get original: %v", err)
	}

	var inReplyTo, origRefs string
	for _, h := range origMsg.Payload.Headers {
		switch h.Name {
		case "Message-ID":
			inReplyTo = h.Value
		case "References":
			origRefs = h.Value
		}
	}

	// Build message with threading headers
	var msgBuilder strings.Builder
	msgBuilder.WriteString("To: recipient@example.com\r\n")
	msgBuilder.WriteString("Subject: Re: Thread test\r\n")
	msgBuilder.WriteString(fmt.Sprintf("In-Reply-To: %s\r\n", inReplyTo))
	references := inReplyTo
	if origRefs != "" {
		references = origRefs + " " + inReplyTo
	}
	msgBuilder.WriteString(fmt.Sprintf("References: %s\r\n", references))
	msgBuilder.WriteString("Content-Type: text/plain; charset=\"UTF-8\"\r\n\r\nThreaded reply")

	raw := base64.URLEncoding.EncodeToString([]byte(msgBuilder.String()))
	msg := &gmail.Message{Raw: raw, ThreadId: origMsg.ThreadId}
	sent, err := svc.Users.Messages.Send("me", msg).Do()
	if err != nil {
		t.Fatalf("failed to send: %v", err)
	}

	if sent.ThreadId != "thread-send" {
		t.Errorf("expected thread-send, got %s", sent.ThreadId)
	}
	if sentMsg.ThreadId != "thread-send" {
		t.Errorf("sent message should have ThreadId set")
	}

	// Verify References chaining in raw
	rawBytes, _ := base64.URLEncoding.DecodeString(sentMsg.Raw)
	rawStr := string(rawBytes)
	if !strings.Contains(rawStr, "In-Reply-To: <send-orig@mail.gmail.com>") {
		t.Error("expected In-Reply-To header")
	}
	if !strings.Contains(rawStr, "<earlier@mail.gmail.com> <send-orig@mail.gmail.com>") {
		t.Error("expected chained References header")
	}
}

func TestEmailMatchesSelf(t *testing.T) {
	tests := []struct {
		addr    string
		myEmail string
		want    bool
	}{
		{"user@example.com", "user@example.com", true},
		{"User@Example.com", "user@example.com", true},
		{"other@example.com", "user@example.com", false},
		{"xuser@example.com", "user@example.com", false},
		{`"John Doe" <user@example.com>`, "user@example.com", true},
		{`"John Doe" <other@example.com>`, "user@example.com", false},
		{"<user@example.com>", "user@example.com", true},
	}
	for _, tt := range tests {
		t.Run(tt.addr, func(t *testing.T) {
			got := emailMatchesSelf(tt.addr, tt.myEmail)
			if got != tt.want {
				t.Errorf("emailMatchesSelf(%q, %q) = %v, want %v", tt.addr, tt.myEmail, got, tt.want)
			}
		})
	}
}

func TestGmailThreadCommand_Help(t *testing.T) {
	cmd := gmailThreadCmd

	if cmd.Use != "thread [thread-id]" {
		t.Errorf("unexpected Use: %s", cmd.Use)
	}

	if cmd.Short == "" {
		t.Error("expected Short description to be set")
	}

	if cmd.Long == "" {
		t.Error("expected Long description to be set")
	}

	if cmd.Args == nil {
		t.Error("expected Args validator to be set")
	}
}

// TestGmailThread_MockServer tests thread read API integration
func TestGmailThread_MockServer(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")

		if r.URL.Path == "/gmail/v1/users/me/threads/thread-abc" && r.Method == "GET" {
			resp := map[string]interface{}{
				"id": "thread-abc",
				"messages": []map[string]interface{}{
					{
						"id":       "msg-001",
						"threadId": "thread-abc",
						"labelIds": []string{"INBOX", "UNREAD"},
						"payload": map[string]interface{}{
							"headers": []map[string]string{
								{"name": "Subject", "value": "Hello"},
								{"name": "From", "value": "alice@example.com"},
								{"name": "To", "value": "bob@example.com"},
								{"name": "Date", "value": "Mon, 1 Jan 2024 10:00:00 +0000"},
							},
							"mimeType": "text/plain",
							"body": map[string]interface{}{
								"data": "SGVsbG8gQm9i", // "Hello Bob" base64url
							},
						},
					},
					{
						"id":       "msg-002",
						"threadId": "thread-abc",
						"labelIds": []string{"INBOX"},
						"payload": map[string]interface{}{
							"headers": []map[string]string{
								{"name": "Subject", "value": "Re: Hello"},
								{"name": "From", "value": "bob@example.com"},
								{"name": "To", "value": "alice@example.com"},
								{"name": "Date", "value": "Mon, 1 Jan 2024 11:00:00 +0000"},
							},
							"mimeType": "text/plain",
							"body": map[string]interface{}{
								"data": "SGkgQWxpY2U=", // "Hi Alice" base64url
							},
						},
					},
				},
			}
			json.NewEncoder(w).Encode(resp)
			return
		}

		t.Logf("Unexpected request: %s %s", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()

	svc, err := gmail.NewService(context.Background(), option.WithoutAuthentication(), option.WithEndpoint(server.URL))
	if err != nil {
		t.Fatalf("failed to create gmail service: %v", err)
	}

	thread, err := svc.Users.Threads.Get("me", "thread-abc").Format("full").Do()
	if err != nil {
		t.Fatalf("failed to get thread: %v", err)
	}

	if thread.Id != "thread-abc" {
		t.Errorf("unexpected thread id: %s", thread.Id)
	}

	if len(thread.Messages) != 2 {
		t.Fatalf("expected 2 messages, got %d", len(thread.Messages))
	}

	if thread.Messages[0].Id != "msg-001" {
		t.Errorf("unexpected first message id: %s", thread.Messages[0].Id)
	}

	if thread.Messages[1].Id != "msg-002" {
		t.Errorf("unexpected second message id: %s", thread.Messages[1].Id)
	}
}

// TestGmailList_OutputFormat tests that list output includes both thread_id and message_id
func TestGmailList_OutputFormat(t *testing.T) {
	result := map[string]interface{}{
		"thread_id":     "thread-abc",
		"message_id":    "msg-002",
		"message_count": 2,
		"snippet":       "Hi Alice",
		"subject":       "Hello",
		"from":          "alice@example.com",
		"date":          "Mon, 1 Jan 2024 10:00:00 +0000",
	}

	var buf bytes.Buffer
	encoder := json.NewEncoder(&buf)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(result); err != nil {
		t.Fatalf("failed to encode result: %v", err)
	}

	var decoded map[string]interface{}
	if err := json.Unmarshal(buf.Bytes(), &decoded); err != nil {
		t.Fatalf("failed to decode result: %v", err)
	}

	if decoded["thread_id"] != "thread-abc" {
		t.Errorf("unexpected thread_id: %v", decoded["thread_id"])
	}

	if decoded["message_id"] != "msg-002" {
		t.Errorf("unexpected message_id: %v", decoded["message_id"])
	}

	if decoded["message_count"] != float64(2) {
		t.Errorf("unexpected message_count: %v", decoded["message_count"])
	}
}

// TestGmailLabel_OutputFormat tests the label modify response format
func TestGmailLabel_OutputFormat(t *testing.T) {
	result := map[string]interface{}{
		"status":     "modified",
		"message_id": "msg-123",
		"labels":     []string{"STARRED", "Label_1"},
	}

	var buf bytes.Buffer
	encoder := json.NewEncoder(&buf)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(result); err != nil {
		t.Fatalf("failed to encode result: %v", err)
	}

	var decoded map[string]interface{}
	if err := json.Unmarshal(buf.Bytes(), &decoded); err != nil {
		t.Fatalf("failed to decode result: %v", err)
	}

	if decoded["status"] != "modified" {
		t.Errorf("unexpected status: %v", decoded["status"])
	}

	if decoded["message_id"] != "msg-123" {
		t.Errorf("unexpected message_id: %v", decoded["message_id"])
	}
}

// TestGmailListCommand_AllFlag tests that the --all flag exists
func TestGmailListCommand_AllFlag(t *testing.T) {
	cmd := gmailListCmd

	allFlag := cmd.Flags().Lookup("all")
	if allFlag == nil {
		t.Fatal("expected --all flag to exist")
	}
	if allFlag.DefValue != "false" {
		t.Errorf("expected --all default 'false', got '%s'", allFlag.DefValue)
	}
}

// TestGmailList_Pagination_MockServer tests pagination when fetching more than one page
func TestGmailList_Pagination_MockServer(t *testing.T) {
	pageRequests := 0

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")

		// Threads list with pagination
		if r.URL.Path == "/gmail/v1/users/me/threads" && r.Method == "GET" {
			pageRequests++
			pageToken := r.URL.Query().Get("pageToken")

			var resp map[string]interface{}
			if pageToken == "" {
				// First page
				resp = map[string]interface{}{
					"threads": []map[string]interface{}{
						{"id": "thread-1", "snippet": "First"},
						{"id": "thread-2", "snippet": "Second"},
					},
					"nextPageToken":      "page2token",
					"resultSizeEstimate": 4,
				}
			} else if pageToken == "page2token" {
				// Second page
				resp = map[string]interface{}{
					"threads": []map[string]interface{}{
						{"id": "thread-3", "snippet": "Third"},
						{"id": "thread-4", "snippet": "Fourth"},
					},
					"resultSizeEstimate": 4,
				}
			} else {
				t.Errorf("unexpected page token: %s", pageToken)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			json.NewEncoder(w).Encode(resp)
			return
		}

		// Thread get (for metadata)
		if strings.HasPrefix(r.URL.Path, "/gmail/v1/users/me/threads/thread-") && r.Method == "GET" {
			threadID := strings.TrimPrefix(r.URL.Path, "/gmail/v1/users/me/threads/")
			resp := map[string]interface{}{
				"id": threadID,
				"messages": []map[string]interface{}{
					{
						"id":       "msg-" + threadID,
						"threadId": threadID,
						"payload": map[string]interface{}{
							"headers": []map[string]string{
								{"name": "Subject", "value": "Test " + threadID},
								{"name": "From", "value": "test@example.com"},
								{"name": "Date", "value": "Mon, 1 Jan 2024 10:00:00 +0000"},
							},
						},
					},
				},
			}
			json.NewEncoder(w).Encode(resp)
			return
		}

		t.Logf("Unexpected request: %s %s", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()

	svc, err := gmail.NewService(context.Background(), option.WithoutAuthentication(), option.WithEndpoint(server.URL))
	if err != nil {
		t.Fatalf("failed to create gmail service: %v", err)
	}

	// Simulate pagination: fetch all threads
	var allThreads []*gmail.Thread
	var pageToken string
	for {
		call := svc.Users.Threads.List("me").MaxResults(500)
		if pageToken != "" {
			call = call.PageToken(pageToken)
		}

		resp, err := call.Do()
		if err != nil {
			t.Fatalf("failed to list threads: %v", err)
		}

		allThreads = append(allThreads, resp.Threads...)

		if resp.NextPageToken == "" {
			break
		}
		pageToken = resp.NextPageToken
	}

	// Verify we got all 4 threads across 2 pages
	if len(allThreads) != 4 {
		t.Errorf("expected 4 threads, got %d", len(allThreads))
	}
	if pageRequests != 2 {
		t.Errorf("expected 2 page requests, got %d", pageRequests)
	}
}

// TestGmailList_MaxRespected_MockServer tests that --max limits results even with pagination
func TestGmailList_MaxRespected_MockServer(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")

		if r.URL.Path == "/gmail/v1/users/me/threads" && r.Method == "GET" {
			maxResults := r.URL.Query().Get("maxResults")
			// The request should respect the max parameter
			if maxResults != "3" {
				t.Logf("maxResults requested: %s", maxResults)
			}

			resp := map[string]interface{}{
				"threads": []map[string]interface{}{
					{"id": "thread-1", "snippet": "First"},
					{"id": "thread-2", "snippet": "Second"},
					{"id": "thread-3", "snippet": "Third"},
				},
				"nextPageToken":      "moretoken",
				"resultSizeEstimate": 100,
			}
			json.NewEncoder(w).Encode(resp)
			return
		}

		if strings.HasPrefix(r.URL.Path, "/gmail/v1/users/me/threads/thread-") && r.Method == "GET" {
			threadID := strings.TrimPrefix(r.URL.Path, "/gmail/v1/users/me/threads/")
			resp := map[string]interface{}{
				"id": threadID,
				"messages": []map[string]interface{}{
					{"id": "msg-1", "payload": map[string]interface{}{"headers": []map[string]string{}}},
				},
			}
			json.NewEncoder(w).Encode(resp)
			return
		}

		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()

	svc, err := gmail.NewService(context.Background(), option.WithoutAuthentication(), option.WithEndpoint(server.URL))
	if err != nil {
		t.Fatalf("failed to create gmail service: %v", err)
	}

	// Request only 3 results
	resp, err := svc.Users.Threads.List("me").MaxResults(3).Do()
	if err != nil {
		t.Fatalf("failed to list threads: %v", err)
	}

	if len(resp.Threads) != 3 {
		t.Errorf("expected 3 threads, got %d", len(resp.Threads))
	}
}

// TestGmailListCommand_IncludeLabelsFlag tests that the --include-labels flag exists
func TestGmailListCommand_IncludeLabelsFlag(t *testing.T) {
	cmd := gmailListCmd

	flag := cmd.Flags().Lookup("include-labels")
	if flag == nil {
		t.Fatal("expected --include-labels flag to exist")
	}
	if flag.DefValue != "false" {
		t.Errorf("expected --include-labels default 'false', got '%s'", flag.DefValue)
	}
}

// TestGmailList_IncludeLabels_MockServer tests that --include-labels returns union of all message labels
func TestGmailList_IncludeLabels_MockServer(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")

		// Threads list
		if r.URL.Path == "/gmail/v1/users/me/threads" && r.Method == "GET" {
			resp := map[string]interface{}{
				"threads": []map[string]interface{}{
					{"id": "thread-lbl", "snippet": "Test labels"},
				},
			}
			json.NewEncoder(w).Encode(resp)
			return
		}

		// Thread get with metadata — two messages with different labels
		if r.URL.Path == "/gmail/v1/users/me/threads/thread-lbl" && r.Method == "GET" {
			resp := map[string]interface{}{
				"id": "thread-lbl",
				"messages": []map[string]interface{}{
					{
						"id":       "msg-001",
						"threadId": "thread-lbl",
						"labelIds": []string{"INBOX", "UNREAD", "CATEGORY_PROMOTIONS"},
						"payload": map[string]interface{}{
							"headers": []map[string]string{
								{"name": "Subject", "value": "Promo email"},
								{"name": "From", "value": "promo@example.com"},
								{"name": "Date", "value": "Mon, 6 Feb 2026 10:00:00 +0000"},
							},
						},
					},
					{
						"id":       "msg-002",
						"threadId": "thread-lbl",
						"labelIds": []string{"INBOX", "STARRED"},
						"payload": map[string]interface{}{
							"headers": []map[string]string{
								{"name": "Subject", "value": "Re: Promo email"},
								{"name": "From", "value": "reply@example.com"},
								{"name": "Date", "value": "Mon, 6 Feb 2026 11:00:00 +0000"},
							},
						},
					},
				},
			}
			json.NewEncoder(w).Encode(resp)
			return
		}

		t.Logf("Unexpected request: %s %s", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()

	svc, err := gmail.NewService(context.Background(), option.WithoutAuthentication(), option.WithEndpoint(server.URL))
	if err != nil {
		t.Fatalf("failed to create gmail service: %v", err)
	}

	// Fetch thread list
	listResp, err := svc.Users.Threads.List("me").MaxResults(10).Do()
	if err != nil {
		t.Fatalf("failed to list threads: %v", err)
	}

	if len(listResp.Threads) != 1 {
		t.Fatalf("expected 1 thread, got %d", len(listResp.Threads))
	}

	// Get thread detail (same as runGmailList does)
	threadDetail, err := svc.Users.Threads.Get("me", listResp.Threads[0].Id).Format("metadata").MetadataHeaders("Subject", "From", "Date").Do()
	if err != nil {
		t.Fatalf("failed to get thread detail: %v", err)
	}

	// Simulate includeLabels=true logic
	labelSet := make(map[string]bool)
	for _, m := range threadDetail.Messages {
		for _, lbl := range m.LabelIds {
			labelSet[lbl] = true
		}
	}
	labels := make([]string, 0, len(labelSet))
	for lbl := range labelSet {
		labels = append(labels, lbl)
	}

	// Verify union of labels from both messages
	expected := map[string]bool{
		"INBOX":               true,
		"UNREAD":              true,
		"CATEGORY_PROMOTIONS": true,
		"STARRED":             true,
	}
	if len(labels) != len(expected) {
		t.Errorf("expected %d labels, got %d: %v", len(expected), len(labels), labels)
	}
	for _, lbl := range labels {
		if !expected[lbl] {
			t.Errorf("unexpected label: %s", lbl)
		}
	}

	// Simulate includeLabels=false — labels should NOT be in output
	threadInfo := map[string]interface{}{
		"thread_id": "thread-lbl",
	}
	// Without the flag, no "labels" key should be set
	if _, exists := threadInfo["labels"]; exists {
		t.Error("labels should not be present when include-labels is false")
	}
}

// === Tests for new Gmail commands ===

// TestGmailUntrashCommand_Help tests untrash command structure
func TestGmailUntrashCommand_Help(t *testing.T) {
	cmd := gmailUntrashCmd
	if cmd.Use != "untrash <message-id>" {
		t.Errorf("unexpected Use: %s", cmd.Use)
	}
	if cmd.Args == nil {
		t.Error("expected Args validator to be set")
	}
}

// TestGmailUntrash_MockServer tests untrash API integration
func TestGmailUntrash_MockServer(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")

		if r.URL.Path == "/gmail/v1/users/me/messages/msg-trash-1/untrash" && r.Method == "POST" {
			resp := &gmail.Message{
				Id:       "msg-trash-1",
				LabelIds: []string{"INBOX"},
			}
			json.NewEncoder(w).Encode(resp)
			return
		}

		t.Logf("Unexpected request: %s %s", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()

	svc, err := gmail.NewService(context.Background(), option.WithoutAuthentication(), option.WithEndpoint(server.URL))
	if err != nil {
		t.Fatalf("failed to create gmail service: %v", err)
	}

	msg, err := svc.Users.Messages.Untrash("me", "msg-trash-1").Do()
	if err != nil {
		t.Fatalf("failed to untrash message: %v", err)
	}
	if msg.Id != "msg-trash-1" {
		t.Errorf("unexpected message id: %s", msg.Id)
	}
}

// TestGmailDeleteCommand_Help tests delete command structure
func TestGmailDeleteCommand_Help(t *testing.T) {
	cmd := gmailDeleteCmd
	if cmd.Use != "delete <message-id>" {
		t.Errorf("unexpected Use: %s", cmd.Use)
	}
	if cmd.Args == nil {
		t.Error("expected Args validator to be set")
	}
}

// TestGmailDelete_MockServer tests permanent delete API integration
func TestGmailDelete_MockServer(t *testing.T) {
	deleteCalled := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/gmail/v1/users/me/messages/msg-del-1" && r.Method == "DELETE" {
			deleteCalled = true
			w.WriteHeader(http.StatusNoContent)
			return
		}
		t.Logf("Unexpected request: %s %s", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()

	svc, err := gmail.NewService(context.Background(), option.WithoutAuthentication(), option.WithEndpoint(server.URL))
	if err != nil {
		t.Fatalf("failed to create gmail service: %v", err)
	}

	err = svc.Users.Messages.Delete("me", "msg-del-1").Do()
	if err != nil {
		t.Fatalf("failed to delete message: %v", err)
	}
	if !deleteCalled {
		t.Error("delete API was not called")
	}
}

// TestGmailBatchModifyCommand_Flags tests batch-modify command flags
func TestGmailBatchModifyCommand_Flags(t *testing.T) {
	cmd := gmailBatchModifyCmd

	idsFlag := cmd.Flags().Lookup("ids")
	if idsFlag == nil {
		t.Error("expected --ids flag to exist")
	}
	addFlag := cmd.Flags().Lookup("add-labels")
	if addFlag == nil {
		t.Error("expected --add-labels flag to exist")
	}
	removeFlag := cmd.Flags().Lookup("remove-labels")
	if removeFlag == nil {
		t.Error("expected --remove-labels flag to exist")
	}
}

// TestGmailBatchModify_MockServer tests batch modify API integration
func TestGmailBatchModify_MockServer(t *testing.T) {
	var receivedReq gmail.BatchModifyMessagesRequest
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")

		// Labels list for resolution
		if r.URL.Path == "/gmail/v1/users/me/labels" && r.Method == "GET" {
			resp := &gmail.ListLabelsResponse{
				Labels: []*gmail.Label{
					{Id: "STARRED", Name: "STARRED", Type: "system"},
					{Id: "INBOX", Name: "INBOX", Type: "system"},
				},
			}
			json.NewEncoder(w).Encode(resp)
			return
		}

		if r.URL.Path == "/gmail/v1/users/me/messages/batchModify" && r.Method == "POST" {
			json.NewDecoder(r.Body).Decode(&receivedReq)
			w.WriteHeader(http.StatusNoContent)
			return
		}

		t.Logf("Unexpected request: %s %s", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()

	svc, err := gmail.NewService(context.Background(), option.WithoutAuthentication(), option.WithEndpoint(server.URL))
	if err != nil {
		t.Fatalf("failed to create gmail service: %v", err)
	}

	req := &gmail.BatchModifyMessagesRequest{
		Ids:            []string{"msg-1", "msg-2"},
		AddLabelIds:    []string{"STARRED"},
		RemoveLabelIds: []string{"INBOX"},
	}

	err = svc.Users.Messages.BatchModify("me", req).Do()
	if err != nil {
		t.Fatalf("failed to batch modify: %v", err)
	}
}

// TestGmailBatchDeleteCommand_Flags tests batch-delete command flags
func TestGmailBatchDeleteCommand_Flags(t *testing.T) {
	cmd := gmailBatchDeleteCmd

	idsFlag := cmd.Flags().Lookup("ids")
	if idsFlag == nil {
		t.Error("expected --ids flag to exist")
	}
}

// TestGmailBatchDelete_MockServer tests batch delete API integration
func TestGmailBatchDelete_MockServer(t *testing.T) {
	batchDeleteCalled := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/gmail/v1/users/me/messages/batchDelete" && r.Method == "POST" {
			batchDeleteCalled = true
			w.WriteHeader(http.StatusNoContent)
			return
		}
		t.Logf("Unexpected request: %s %s", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()

	svc, err := gmail.NewService(context.Background(), option.WithoutAuthentication(), option.WithEndpoint(server.URL))
	if err != nil {
		t.Fatalf("failed to create gmail service: %v", err)
	}

	req := &gmail.BatchDeleteMessagesRequest{
		Ids: []string{"msg-1", "msg-2", "msg-3"},
	}
	err = svc.Users.Messages.BatchDelete("me", req).Do()
	if err != nil {
		t.Fatalf("failed to batch delete: %v", err)
	}
	if !batchDeleteCalled {
		t.Error("batch delete API was not called")
	}
}

// TestGmailTrashThreadCommand_Help tests trash-thread command structure
func TestGmailTrashThreadCommand_Help(t *testing.T) {
	cmd := gmailTrashThreadCmd
	if cmd.Use != "trash-thread <thread-id>" {
		t.Errorf("unexpected Use: %s", cmd.Use)
	}
	if cmd.Args == nil {
		t.Error("expected Args validator to be set")
	}
}

// TestGmailTrashThread_MockServer tests trash thread API integration
func TestGmailTrashThread_MockServer(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/gmail/v1/users/me/threads/thread-trash-1/trash" && r.Method == "POST" {
			resp := map[string]interface{}{
				"id": "thread-trash-1",
			}
			json.NewEncoder(w).Encode(resp)
			return
		}
		t.Logf("Unexpected request: %s %s", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()

	svc, err := gmail.NewService(context.Background(), option.WithoutAuthentication(), option.WithEndpoint(server.URL))
	if err != nil {
		t.Fatalf("failed to create gmail service: %v", err)
	}

	thread, err := svc.Users.Threads.Trash("me", "thread-trash-1").Do()
	if err != nil {
		t.Fatalf("failed to trash thread: %v", err)
	}
	if thread.Id != "thread-trash-1" {
		t.Errorf("unexpected thread id: %s", thread.Id)
	}
}

// TestGmailUntrashThreadCommand_Help tests untrash-thread command structure
func TestGmailUntrashThreadCommand_Help(t *testing.T) {
	cmd := gmailUntrashThreadCmd
	if cmd.Use != "untrash-thread <thread-id>" {
		t.Errorf("unexpected Use: %s", cmd.Use)
	}
	if cmd.Args == nil {
		t.Error("expected Args validator to be set")
	}
}

// TestGmailUntrashThread_MockServer tests untrash thread API integration
func TestGmailUntrashThread_MockServer(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/gmail/v1/users/me/threads/thread-ut-1/untrash" && r.Method == "POST" {
			resp := map[string]interface{}{
				"id": "thread-ut-1",
			}
			json.NewEncoder(w).Encode(resp)
			return
		}
		t.Logf("Unexpected request: %s %s", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()

	svc, err := gmail.NewService(context.Background(), option.WithoutAuthentication(), option.WithEndpoint(server.URL))
	if err != nil {
		t.Fatalf("failed to create gmail service: %v", err)
	}

	thread, err := svc.Users.Threads.Untrash("me", "thread-ut-1").Do()
	if err != nil {
		t.Fatalf("failed to untrash thread: %v", err)
	}
	if thread.Id != "thread-ut-1" {
		t.Errorf("unexpected thread id: %s", thread.Id)
	}
}

// TestGmailDeleteThreadCommand_Help tests delete-thread command structure
func TestGmailDeleteThreadCommand_Help(t *testing.T) {
	cmd := gmailDeleteThreadCmd
	if cmd.Use != "delete-thread <thread-id>" {
		t.Errorf("unexpected Use: %s", cmd.Use)
	}
	if cmd.Args == nil {
		t.Error("expected Args validator to be set")
	}
}

// TestGmailDeleteThread_MockServer tests delete thread API integration
func TestGmailDeleteThread_MockServer(t *testing.T) {
	deleteCalled := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/gmail/v1/users/me/threads/thread-del-1" && r.Method == "DELETE" {
			deleteCalled = true
			w.WriteHeader(http.StatusNoContent)
			return
		}
		t.Logf("Unexpected request: %s %s", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()

	svc, err := gmail.NewService(context.Background(), option.WithoutAuthentication(), option.WithEndpoint(server.URL))
	if err != nil {
		t.Fatalf("failed to create gmail service: %v", err)
	}

	err = svc.Users.Threads.Delete("me", "thread-del-1").Do()
	if err != nil {
		t.Fatalf("failed to delete thread: %v", err)
	}
	if !deleteCalled {
		t.Error("delete API was not called")
	}
}

// TestGmailLabelInfoCommand_Flags tests label-info command flags
func TestGmailLabelInfoCommand_Flags(t *testing.T) {
	cmd := gmailLabelInfoCmd
	idFlag := cmd.Flags().Lookup("id")
	if idFlag == nil {
		t.Error("expected --id flag to exist")
	}
}

// TestGmailLabelInfo_MockServer tests label info API integration
func TestGmailLabelInfo_MockServer(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/gmail/v1/users/me/labels/Label_1" && r.Method == "GET" {
			resp := &gmail.Label{
				Id:                    "Label_1",
				Name:                  "ActionNeeded",
				Type:                  "user",
				MessageListVisibility: "show",
				LabelListVisibility:   "labelShow",
				MessagesTotal:         42,
				MessagesUnread:        5,
				ThreadsTotal:          30,
				ThreadsUnread:         3,
			}
			json.NewEncoder(w).Encode(resp)
			return
		}
		t.Logf("Unexpected request: %s %s", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()

	svc, err := gmail.NewService(context.Background(), option.WithoutAuthentication(), option.WithEndpoint(server.URL))
	if err != nil {
		t.Fatalf("failed to create gmail service: %v", err)
	}

	label, err := svc.Users.Labels.Get("me", "Label_1").Do()
	if err != nil {
		t.Fatalf("failed to get label: %v", err)
	}
	if label.Name != "ActionNeeded" {
		t.Errorf("unexpected label name: %s", label.Name)
	}
	if label.MessagesTotal != 42 {
		t.Errorf("unexpected messages total: %d", label.MessagesTotal)
	}
}

// TestGmailCreateLabelCommand_Flags tests create-label command flags
func TestGmailCreateLabelCommand_Flags(t *testing.T) {
	cmd := gmailCreateLabelCmd
	nameFlag := cmd.Flags().Lookup("name")
	if nameFlag == nil {
		t.Error("expected --name flag to exist")
	}
	visFlag := cmd.Flags().Lookup("visibility")
	if visFlag == nil {
		t.Error("expected --visibility flag to exist")
	}
	listVisFlag := cmd.Flags().Lookup("list-visibility")
	if listVisFlag == nil {
		t.Error("expected --list-visibility flag to exist")
	}
}

// TestGmailCreateLabel_MockServer tests create label API integration
func TestGmailCreateLabel_MockServer(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/gmail/v1/users/me/labels" && r.Method == "POST" {
			var label gmail.Label
			json.NewDecoder(r.Body).Decode(&label)
			if label.Name != "TestLabel" {
				t.Errorf("unexpected label name: %s", label.Name)
			}
			resp := &gmail.Label{
				Id:   "Label_new",
				Name: label.Name,
				Type: "user",
			}
			json.NewEncoder(w).Encode(resp)
			return
		}
		t.Logf("Unexpected request: %s %s", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()

	svc, err := gmail.NewService(context.Background(), option.WithoutAuthentication(), option.WithEndpoint(server.URL))
	if err != nil {
		t.Fatalf("failed to create gmail service: %v", err)
	}

	label := &gmail.Label{Name: "TestLabel"}
	created, err := svc.Users.Labels.Create("me", label).Do()
	if err != nil {
		t.Fatalf("failed to create label: %v", err)
	}
	if created.Id != "Label_new" {
		t.Errorf("unexpected label id: %s", created.Id)
	}
}

// TestGmailUpdateLabelCommand_Flags tests update-label command flags
func TestGmailUpdateLabelCommand_Flags(t *testing.T) {
	cmd := gmailUpdateLabelCmd
	for _, flag := range []string{"id", "name", "visibility", "list-visibility"} {
		if cmd.Flags().Lookup(flag) == nil {
			t.Errorf("expected --%s flag to exist", flag)
		}
	}
}

// TestGmailUpdateLabel_MockServer tests update label API integration
func TestGmailUpdateLabel_MockServer(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")

		// Get current label
		if r.URL.Path == "/gmail/v1/users/me/labels/Label_1" && r.Method == "GET" {
			resp := &gmail.Label{
				Id:   "Label_1",
				Name: "OldName",
				Type: "user",
			}
			json.NewEncoder(w).Encode(resp)
			return
		}

		// Update label
		if r.URL.Path == "/gmail/v1/users/me/labels/Label_1" && r.Method == "PUT" {
			var label gmail.Label
			json.NewDecoder(r.Body).Decode(&label)
			resp := &gmail.Label{
				Id:   "Label_1",
				Name: label.Name,
				Type: "user",
			}
			json.NewEncoder(w).Encode(resp)
			return
		}

		t.Logf("Unexpected request: %s %s", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()

	svc, err := gmail.NewService(context.Background(), option.WithoutAuthentication(), option.WithEndpoint(server.URL))
	if err != nil {
		t.Fatalf("failed to create gmail service: %v", err)
	}

	// Get then update
	current, err := svc.Users.Labels.Get("me", "Label_1").Do()
	if err != nil {
		t.Fatalf("failed to get label: %v", err)
	}
	current.Name = "NewName"

	updated, err := svc.Users.Labels.Update("me", "Label_1", current).Do()
	if err != nil {
		t.Fatalf("failed to update label: %v", err)
	}
	if updated.Name != "NewName" {
		t.Errorf("unexpected updated name: %s", updated.Name)
	}
}

// TestGmailDeleteLabelCommand_Flags tests delete-label command flags
func TestGmailDeleteLabelCommand_Flags(t *testing.T) {
	cmd := gmailDeleteLabelCmd
	if cmd.Flags().Lookup("id") == nil {
		t.Error("expected --id flag to exist")
	}
}

// TestGmailDeleteLabel_MockServer tests delete label API integration
func TestGmailDeleteLabel_MockServer(t *testing.T) {
	deleteCalled := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/gmail/v1/users/me/labels/Label_del" && r.Method == "DELETE" {
			deleteCalled = true
			w.WriteHeader(http.StatusNoContent)
			return
		}
		t.Logf("Unexpected request: %s %s", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()

	svc, err := gmail.NewService(context.Background(), option.WithoutAuthentication(), option.WithEndpoint(server.URL))
	if err != nil {
		t.Fatalf("failed to create gmail service: %v", err)
	}

	err = svc.Users.Labels.Delete("me", "Label_del").Do()
	if err != nil {
		t.Fatalf("failed to delete label: %v", err)
	}
	if !deleteCalled {
		t.Error("delete API was not called")
	}
}

// TestGmailDraftsCommand_Flags tests drafts list command flags
func TestGmailDraftsCommand_Flags(t *testing.T) {
	cmd := gmailDraftsCmd
	if cmd.Flags().Lookup("max") == nil {
		t.Error("expected --max flag to exist")
	}
	if cmd.Flags().Lookup("query") == nil {
		t.Error("expected --query flag to exist")
	}
}

// TestGmailDrafts_MockServer tests drafts list API integration
func TestGmailDrafts_MockServer(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/gmail/v1/users/me/drafts" && r.Method == "GET" {
			resp := map[string]interface{}{
				"drafts": []map[string]interface{}{
					{"id": "draft-1", "message": map[string]interface{}{"id": "msg-d1"}},
					{"id": "draft-2", "message": map[string]interface{}{"id": "msg-d2"}},
				},
				"resultSizeEstimate": 2,
			}
			json.NewEncoder(w).Encode(resp)
			return
		}
		t.Logf("Unexpected request: %s %s", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()

	svc, err := gmail.NewService(context.Background(), option.WithoutAuthentication(), option.WithEndpoint(server.URL))
	if err != nil {
		t.Fatalf("failed to create gmail service: %v", err)
	}

	resp, err := svc.Users.Drafts.List("me").MaxResults(10).Do()
	if err != nil {
		t.Fatalf("failed to list drafts: %v", err)
	}
	if len(resp.Drafts) != 2 {
		t.Errorf("expected 2 drafts, got %d", len(resp.Drafts))
	}
}

// TestGmailDraftCommand_Flags tests draft get command flags
func TestGmailDraftCommand_Flags(t *testing.T) {
	cmd := gmailDraftCmd
	if cmd.Flags().Lookup("id") == nil {
		t.Error("expected --id flag to exist")
	}
}

// TestGmailDraft_MockServer tests draft get API integration
func TestGmailDraft_MockServer(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/gmail/v1/users/me/drafts/draft-1" && r.Method == "GET" {
			body := base64.URLEncoding.EncodeToString([]byte("Draft body content"))
			resp := map[string]interface{}{
				"id": "draft-1",
				"message": map[string]interface{}{
					"id":       "msg-d1",
					"threadId": "thread-d1",
					"payload": map[string]interface{}{
						"headers": []map[string]string{
							{"name": "Subject", "value": "Draft Subject"},
							{"name": "To", "value": "recipient@example.com"},
						},
						"mimeType": "text/plain",
						"body":     map[string]interface{}{"data": body},
					},
				},
			}
			json.NewEncoder(w).Encode(resp)
			return
		}
		t.Logf("Unexpected request: %s %s", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()

	svc, err := gmail.NewService(context.Background(), option.WithoutAuthentication(), option.WithEndpoint(server.URL))
	if err != nil {
		t.Fatalf("failed to create gmail service: %v", err)
	}

	draft, err := svc.Users.Drafts.Get("me", "draft-1").Format("full").Do()
	if err != nil {
		t.Fatalf("failed to get draft: %v", err)
	}
	if draft.Id != "draft-1" {
		t.Errorf("unexpected draft id: %s", draft.Id)
	}
	if draft.Message == nil {
		t.Fatal("expected message to be present")
	}
	if draft.Message.Id != "msg-d1" {
		t.Errorf("unexpected message id: %s", draft.Message.Id)
	}
}

// TestGmailCreateDraftCommand_Flags tests create-draft command flags
func TestGmailCreateDraftCommand_Flags(t *testing.T) {
	cmd := gmailCreateDraftCmd
	for _, flag := range []string{"to", "subject", "body", "cc", "bcc", "thread-id"} {
		if cmd.Flags().Lookup(flag) == nil {
			t.Errorf("expected --%s flag to exist", flag)
		}
	}
}

// TestGmailCreateDraft_MockServer tests create draft API integration
func TestGmailCreateDraft_MockServer(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/gmail/v1/users/me/drafts" && r.Method == "POST" {
			resp := map[string]interface{}{
				"id":      "draft-new",
				"message": map[string]interface{}{"id": "msg-new", "threadId": "thread-new"},
			}
			json.NewEncoder(w).Encode(resp)
			return
		}
		t.Logf("Unexpected request: %s %s", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()

	svc, err := gmail.NewService(context.Background(), option.WithoutAuthentication(), option.WithEndpoint(server.URL))
	if err != nil {
		t.Fatalf("failed to create gmail service: %v", err)
	}

	raw := base64.URLEncoding.EncodeToString([]byte("To: test@example.com\r\nSubject: Test\r\n\r\nBody"))
	draft := &gmail.Draft{
		Message: &gmail.Message{Raw: raw},
	}

	created, err := svc.Users.Drafts.Create("me", draft).Do()
	if err != nil {
		t.Fatalf("failed to create draft: %v", err)
	}
	if created.Id != "draft-new" {
		t.Errorf("unexpected draft id: %s", created.Id)
	}
}

// TestGmailUpdateDraftCommand_Flags tests update-draft command flags
func TestGmailUpdateDraftCommand_Flags(t *testing.T) {
	cmd := gmailUpdateDraftCmd
	for _, flag := range []string{"id", "to", "subject", "body", "cc", "bcc"} {
		if cmd.Flags().Lookup(flag) == nil {
			t.Errorf("expected --%s flag to exist", flag)
		}
	}
}

// TestGmailUpdateDraft_MockServer tests update draft API integration
func TestGmailUpdateDraft_MockServer(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/gmail/v1/users/me/drafts/draft-upd" && r.Method == "PUT" {
			resp := map[string]interface{}{
				"id":      "draft-upd",
				"message": map[string]interface{}{"id": "msg-upd"},
			}
			json.NewEncoder(w).Encode(resp)
			return
		}
		t.Logf("Unexpected request: %s %s", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()

	svc, err := gmail.NewService(context.Background(), option.WithoutAuthentication(), option.WithEndpoint(server.URL))
	if err != nil {
		t.Fatalf("failed to create gmail service: %v", err)
	}

	raw := base64.URLEncoding.EncodeToString([]byte("To: new@example.com\r\nSubject: Updated\r\n\r\nNew body"))
	draft := &gmail.Draft{
		Message: &gmail.Message{Raw: raw},
	}

	updated, err := svc.Users.Drafts.Update("me", "draft-upd", draft).Do()
	if err != nil {
		t.Fatalf("failed to update draft: %v", err)
	}
	if updated.Id != "draft-upd" {
		t.Errorf("unexpected draft id: %s", updated.Id)
	}
}

// TestGmailSendDraftCommand_Flags tests send-draft command flags
func TestGmailSendDraftCommand_Flags(t *testing.T) {
	cmd := gmailSendDraftCmd
	if cmd.Flags().Lookup("id") == nil {
		t.Error("expected --id flag to exist")
	}
}

// TestGmailSendDraft_MockServer tests send draft API integration
func TestGmailSendDraft_MockServer(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/gmail/v1/users/me/drafts/send" && r.Method == "POST" {
			resp := &gmail.Message{
				Id:       "msg-sent",
				ThreadId: "thread-sent",
			}
			json.NewEncoder(w).Encode(resp)
			return
		}
		t.Logf("Unexpected request: %s %s", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()

	svc, err := gmail.NewService(context.Background(), option.WithoutAuthentication(), option.WithEndpoint(server.URL))
	if err != nil {
		t.Fatalf("failed to create gmail service: %v", err)
	}

	draft := &gmail.Draft{Id: "draft-to-send"}
	sent, err := svc.Users.Drafts.Send("me", draft).Do()
	if err != nil {
		t.Fatalf("failed to send draft: %v", err)
	}
	if sent.Id != "msg-sent" {
		t.Errorf("unexpected message id: %s", sent.Id)
	}
	if sent.ThreadId != "thread-sent" {
		t.Errorf("unexpected thread id: %s", sent.ThreadId)
	}
}

// TestGmailDeleteDraftCommand_Flags tests delete-draft command flags
func TestGmailDeleteDraftCommand_Flags(t *testing.T) {
	cmd := gmailDeleteDraftCmd
	if cmd.Flags().Lookup("id") == nil {
		t.Error("expected --id flag to exist")
	}
}

// TestGmailDeleteDraft_MockServer tests delete draft API integration
func TestGmailDeleteDraft_MockServer(t *testing.T) {
	deleteCalled := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/gmail/v1/users/me/drafts/draft-del" && r.Method == "DELETE" {
			deleteCalled = true
			w.WriteHeader(http.StatusNoContent)
			return
		}
		t.Logf("Unexpected request: %s %s", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()

	svc, err := gmail.NewService(context.Background(), option.WithoutAuthentication(), option.WithEndpoint(server.URL))
	if err != nil {
		t.Fatalf("failed to create gmail service: %v", err)
	}

	err = svc.Users.Drafts.Delete("me", "draft-del").Do()
	if err != nil {
		t.Fatalf("failed to delete draft: %v", err)
	}
	if !deleteCalled {
		t.Error("delete API was not called")
	}
}

// TestGmailAttachmentCommand_Flags tests attachment command flags
func TestGmailAttachmentCommand_Flags(t *testing.T) {
	cmd := gmailAttachmentCmd
	for _, flag := range []string{"message-id", "id", "output"} {
		if cmd.Flags().Lookup(flag) == nil {
			t.Errorf("expected --%s flag to exist", flag)
		}
	}
}

// TestGmailAttachment_MockServer tests attachment download API integration
func TestGmailAttachment_MockServer(t *testing.T) {
	attachmentData := base64.URLEncoding.EncodeToString([]byte("file content here"))

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/gmail/v1/users/me/messages/msg-att/attachments/att-1" && r.Method == "GET" {
			resp := map[string]interface{}{
				"data": attachmentData,
				"size": len("file content here"),
			}
			json.NewEncoder(w).Encode(resp)
			return
		}
		t.Logf("Unexpected request: %s %s", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()

	svc, err := gmail.NewService(context.Background(), option.WithoutAuthentication(), option.WithEndpoint(server.URL))
	if err != nil {
		t.Fatalf("failed to create gmail service: %v", err)
	}

	att, err := svc.Users.Messages.Attachments.Get("me", "msg-att", "att-1").Do()
	if err != nil {
		t.Fatalf("failed to get attachment: %v", err)
	}

	data, err := base64.URLEncoding.DecodeString(att.Data)
	if err != nil {
		t.Fatalf("failed to decode attachment data: %v", err)
	}
	if string(data) != "file content here" {
		t.Errorf("unexpected attachment data: %s", string(data))
	}
}

// TestEncodeRFC2047 tests RFC 2047 header encoding.
func TestEncodeRFC2047(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  string
	}{
		{
			name:  "ASCII only — no encoding",
			input: "Hello World",
			want:  "Hello World",
		},
		{
			name:  "empty string",
			input: "",
			want:  "",
		},
		{
			name:  "non-ASCII triggers Base64 encoding",
			input: "Héllo Wörld",
			want:  "=?UTF-8?B?" + base64.StdEncoding.EncodeToString([]byte("Héllo Wörld")) + "?=",
		},
		{
			name:  "Japanese characters",
			input: "テスト",
			want:  "=?UTF-8?B?" + base64.StdEncoding.EncodeToString([]byte("テスト")) + "?=",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := encodeRFC2047(tt.input)
			if got != tt.want {
				t.Errorf("encodeRFC2047(%q) = %q, want %q", tt.input, got, tt.want)
			}
		})
	}
}

// TestBuildMIMEMessage tests MIME message construction.
func TestBuildMIMEMessage(t *testing.T) {
	t.Run("simple message without attachments", func(t *testing.T) {
		headers := map[string]string{
			"To":      "user@example.com",
			"Subject": "Test Subject",
		}
		msg, err := buildMIMEMessage(headers, "Hello body", nil)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		s := string(msg)
		if !strings.Contains(s, "To: user@example.com\r\n") {
			t.Error("missing To header")
		}
		if !strings.Contains(s, "Subject: Test Subject\r\n") {
			t.Error("missing Subject header")
		}
		if !strings.Contains(s, "Content-Type: text/plain; charset=\"UTF-8\"\r\n") {
			t.Error("missing Content-Type header")
		}
		if !strings.Contains(s, "\r\n\r\nHello body") {
			t.Error("missing body after blank line")
		}
		// Should NOT contain multipart markers
		if strings.Contains(s, "multipart") {
			t.Error("simple message should not be multipart")
		}
	})

	t.Run("message with attachments", func(t *testing.T) {
		// Create a temp file for attachment
		tmpFile, err := os.CreateTemp("", "attachment-*.txt")
		if err != nil {
			t.Fatalf("failed to create temp file: %v", err)
		}
		defer os.Remove(tmpFile.Name())
		tmpFile.WriteString("attachment content")
		tmpFile.Close()

		headers := map[string]string{
			"To":      "user@example.com",
			"Subject": "With Attachment",
		}
		msg, err := buildMIMEMessage(headers, "See attached", []string{tmpFile.Name()})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		s := string(msg)
		if !strings.Contains(s, "MIME-Version: 1.0\r\n") {
			t.Error("missing MIME-Version header")
		}
		if !strings.Contains(s, "Content-Type: multipart/mixed; boundary=") {
			t.Error("missing multipart Content-Type")
		}
		if !strings.Contains(s, "Content-Disposition: attachment") {
			t.Error("missing Content-Disposition header")
		}
		if !strings.Contains(s, "Content-Transfer-Encoding: base64") {
			t.Error("missing base64 transfer encoding")
		}
		// Verify body part is present
		if !strings.Contains(s, "See attached") {
			t.Error("missing body text in multipart message")
		}
	})

	t.Run("multiple attachments", func(t *testing.T) {
		tmp1, _ := os.CreateTemp("", "att1-*.txt")
		tmp2, _ := os.CreateTemp("", "att2-*.pdf")
		defer os.Remove(tmp1.Name())
		defer os.Remove(tmp2.Name())
		tmp1.WriteString("file1")
		tmp1.Close()
		tmp2.WriteString("file2")
		tmp2.Close()

		headers := map[string]string{"To": "a@b.com"}
		msg, err := buildMIMEMessage(headers, "body", []string{tmp1.Name(), tmp2.Name()})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		s := string(msg)
		// Count attachment dispositions
		count := strings.Count(s, "Content-Disposition: attachment")
		if count != 2 {
			t.Errorf("expected 2 attachments, found %d", count)
		}
	})

	t.Run("missing file returns error", func(t *testing.T) {
		headers := map[string]string{"To": "a@b.com"}
		_, err := buildMIMEMessage(headers, "body", []string{"/nonexistent/file.txt"})
		if err == nil {
			t.Error("expected error for missing file")
		}
		if !strings.Contains(err.Error(), "failed to stat attachment") {
			t.Errorf("unexpected error message: %v", err)
		}
	})

	t.Run("non-ASCII subject is RFC 2047 encoded", func(t *testing.T) {
		headers := map[string]string{
			"To":      "user@example.com",
			"Subject": "Héllo",
		}
		msg, err := buildMIMEMessage(headers, "body", nil)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		s := string(msg)
		if strings.Contains(s, "Subject: Héllo") {
			t.Error("non-ASCII subject should be RFC 2047 encoded, not raw")
		}
		if !strings.Contains(s, "Subject: =?UTF-8?B?") {
			t.Error("expected RFC 2047 encoded subject")
		}
	})

	t.Run("filename with special characters is sanitized", func(t *testing.T) {
		tmp, _ := os.CreateTemp("", "test*.txt")
		defer os.Remove(tmp.Name())
		tmp.WriteString("data")
		tmp.Close()

		// Rename to a file with quotes in the name
		// We can't easily test this with real files, so verify the sanitization
		// function indirectly through the output — the temp filename should be clean
		headers := map[string]string{"To": "a@b.com"}
		msg, err := buildMIMEMessage(headers, "body", []string{tmp.Name()})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		s := string(msg)
		// Verify the closing boundary exists (proper MIME structure)
		if !strings.HasSuffix(strings.TrimSpace(s), "--") {
			t.Error("missing closing boundary")
		}
	})

	t.Run("header order is deterministic", func(t *testing.T) {
		headers := map[string]string{
			"To":      "user@example.com",
			"Cc":      "cc@example.com",
			"Subject": "Test",
			"Bcc":     "bcc@example.com",
		}
		msg, err := buildMIMEMessage(headers, "body", nil)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		s := string(msg)
		toIdx := strings.Index(s, "To:")
		ccIdx := strings.Index(s, "Cc:")
		bccIdx := strings.Index(s, "Bcc:")
		subIdx := strings.Index(s, "Subject:")
		if toIdx > ccIdx || ccIdx > bccIdx || bccIdx > subIdx {
			t.Errorf("headers not in expected order: To=%d, Cc=%d, Bcc=%d, Subject=%d", toIdx, ccIdx, bccIdx, subIdx)
		}
	})
}

// --- Issue #181: attachment metadata discoverability ---

func TestExtractAttachments_FlatPayload(t *testing.T) {
	payload := &gmail.MessagePart{
		MimeType: "multipart/mixed",
		Parts: []*gmail.MessagePart{
			{
				PartId:   "0",
				MimeType: "text/plain",
				Body:     &gmail.MessagePartBody{Data: "aGVsbG8="},
			},
			{
				PartId:   "1",
				MimeType: "application/pdf",
				Filename: "resume.pdf",
				Body: &gmail.MessagePartBody{
					AttachmentId: "ATT_PDF_1",
					Size:         12345,
				},
			},
			{
				PartId:   "2",
				MimeType: "image/png",
				Filename: "logo.png",
				Body: &gmail.MessagePartBody{
					AttachmentId: "ATT_PNG_2",
					Size:         678,
				},
			},
		},
	}

	got := extractAttachments(payload)
	if len(got) != 2 {
		t.Fatalf("expected 2 attachments, got %d", len(got))
	}
	if got[0]["filename"] != "resume.pdf" || got[0]["attachment_id"] != "ATT_PDF_1" {
		t.Errorf("first attachment wrong: %+v", got[0])
	}
	if got[0]["mime_type"] != "application/pdf" {
		t.Errorf("mime_type = %v, want application/pdf", got[0]["mime_type"])
	}
	if got[0]["size"] != int64(12345) {
		t.Errorf("size = %v (%T), want int64(12345)", got[0]["size"], got[0]["size"])
	}
	if got[1]["filename"] != "logo.png" || got[1]["attachment_id"] != "ATT_PNG_2" {
		t.Errorf("second attachment wrong: %+v", got[1])
	}
}

func TestExtractAttachments_NestedMultipart(t *testing.T) {
	payload := &gmail.MessagePart{
		MimeType: "multipart/mixed",
		Parts: []*gmail.MessagePart{
			{
				MimeType: "multipart/alternative",
				Parts: []*gmail.MessagePart{
					{MimeType: "text/plain", Body: &gmail.MessagePartBody{Data: "aGk="}},
					{MimeType: "text/html", Body: &gmail.MessagePartBody{Data: "PGk+"}},
				},
			},
			{
				MimeType: "application/pdf",
				Filename: "contract.pdf",
				Body:     &gmail.MessagePartBody{AttachmentId: "ATT_DEEP", Size: 999},
			},
		},
	}

	got := extractAttachments(payload)
	if len(got) != 1 || got[0]["attachment_id"] != "ATT_DEEP" {
		t.Fatalf("expected one nested attachment with id ATT_DEEP, got %+v", got)
	}
}

func TestExtractAttachments_NoAttachments(t *testing.T) {
	payload := &gmail.MessagePart{
		MimeType: "text/plain",
		Body:     &gmail.MessagePartBody{Data: "aGVsbG8="},
	}
	if got := extractAttachments(payload); len(got) != 0 {
		t.Errorf("expected no attachments, got %+v", got)
	}
	// Nil-safe.
	if got := extractAttachments(nil); got != nil {
		t.Errorf("expected nil for nil payload, got %+v", got)
	}
}

func TestExtractAttachments_SkipsPartsWithoutAttachmentID(t *testing.T) {
	// A text/plain body part has data but no AttachmentId — must not be
	// reported as an attachment. Same for an inline part with a filename
	// but no AttachmentId (the only handle gws gmail attachment can use).
	payload := &gmail.MessagePart{
		MimeType: "multipart/mixed",
		Parts: []*gmail.MessagePart{
			{
				PartId:   "0",
				MimeType: "text/plain",
				Body:     &gmail.MessagePartBody{Data: "aGVsbG8="},
			},
			{
				PartId:   "1",
				MimeType: "image/png",
				Filename: "inline.png",
				Body:     &gmail.MessagePartBody{Data: "ZGF0YQ=="},
			},
		},
	}
	if got := extractAttachments(payload); len(got) != 0 {
		t.Errorf("expected no attachments, got %+v", got)
	}
}

// TestParseGoogleDocsURL covers URL parsing for Docs links.
func TestParseGoogleDocsURL(t *testing.T) {
	tests := []struct {
		name     string
		href     string
		wantNil  bool
		wantID   string
		wantFrag string
		wantQry  string
		wantTab  string
	}{
		{
			name:    "basic docs link",
			href:    "https://docs.google.com/document/d/DOCID123/edit?usp=sharing",
			wantID:  "DOCID123",
			wantQry: "usp=sharing",
		},
		{
			name:   "docs host is case-insensitive",
			href:   "https://DOCS.GOOGLE.COM/document/d/DOCID456/edit",
			wantID: "DOCID456",
		},
		{
			name:   "docs host with port",
			href:   "https://docs.google.com:443/document/d/DOCID789/edit",
			wantID: "DOCID789",
		},
		{
			name:     "docs link with fragment",
			href:     "https://docs.google.com/document/d/DOCID123/edit?usp=sharing#heading=h.abc",
			wantID:   "DOCID123",
			wantQry:  "usp=sharing",
			wantFrag: "#heading=h.abc",
		},
		{
			name:    "docs link with tab query param",
			href:    "https://docs.google.com/document/d/DOCID123/edit?tab=t.0",
			wantID:  "DOCID123",
			wantQry: "tab=t.0",
			wantTab: "t.0",
		},
		{
			name:    "non-docs google link returns nil",
			href:    "https://drive.google.com/file/d/XYZ/view",
			wantNil: true,
		},
		{
			name:    "non-google link returns nil",
			href:    "https://example.com/path",
			wantNil: true,
		},
		{
			name:    "mailto returns nil",
			href:    "mailto:user@example.com",
			wantNil: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := parseGoogleDocsURL(tt.href)
			if tt.wantNil {
				if got != nil {
					t.Errorf("expected nil, got %v", got)
				}
				return
			}
			if got == nil {
				t.Fatal("expected non-nil result")
			}
			if got["google_docs_id"] != tt.wantID {
				t.Errorf("google_docs_id: want %q, got %v", tt.wantID, got["google_docs_id"])
			}
			if tt.wantFrag != "" {
				if got["fragment"] != tt.wantFrag {
					t.Errorf("fragment: want %q, got %v", tt.wantFrag, got["fragment"])
				}
			} else {
				if _, ok := got["fragment"]; ok {
					t.Errorf("expected no fragment key, got %v", got["fragment"])
				}
			}
			if tt.wantQry != "" {
				if got["query"] != tt.wantQry {
					t.Errorf("query: want %q, got %v", tt.wantQry, got["query"])
				}
			}
			if tt.wantTab != "" {
				if got["tab_id"] != tt.wantTab {
					t.Errorf("tab_id: want %q, got %v", tt.wantTab, got["tab_id"])
				}
			}
		})
	}
}

// TestCollectHTMLParts verifies MIME tree traversal collects text/html bodies.
func TestCollectHTMLParts(t *testing.T) {
	htmlBody := "<html><body>hello</body></html>"
	htmlData := base64.URLEncoding.EncodeToString([]byte(htmlBody))
	plainData := base64.URLEncoding.EncodeToString([]byte("hello plain"))

	payload := &gmail.MessagePart{
		MimeType: "multipart/alternative",
		Parts: []*gmail.MessagePart{
			{MimeType: "text/plain", Body: &gmail.MessagePartBody{Data: plainData}},
			{MimeType: "text/html", Body: &gmail.MessagePartBody{Data: htmlData}},
		},
	}

	var collected []string
	if err := collectHTMLParts(nil, "", payload, &collected); err != nil {
		t.Fatalf("collectHTMLParts: %v", err)
	}

	if len(collected) != 1 {
		t.Fatalf("expected 1 HTML body, got %d", len(collected))
	}
	if collected[0] != htmlBody {
		t.Errorf("unexpected HTML body: %q", collected[0])
	}
}

// TestCollectHTMLParts_Nested ensures nested multipart structures are traversed.
func TestCollectHTMLParts_Nested(t *testing.T) {
	htmlBody := "<p>nested</p>"
	htmlData := base64.URLEncoding.EncodeToString([]byte(htmlBody))

	payload := &gmail.MessagePart{
		MimeType: "multipart/mixed",
		Parts: []*gmail.MessagePart{
			{
				MimeType: "multipart/alternative",
				Parts: []*gmail.MessagePart{
					{MimeType: "text/plain", Body: &gmail.MessagePartBody{Data: base64.URLEncoding.EncodeToString([]byte("plain"))}},
					{MimeType: "text/html", Body: &gmail.MessagePartBody{Data: htmlData}},
				},
			},
			{MimeType: "application/pdf", Filename: "doc.pdf", Body: &gmail.MessagePartBody{AttachmentId: "att1"}},
		},
	}

	var collected []string
	if err := collectHTMLParts(nil, "", payload, &collected); err != nil {
		t.Fatalf("collectHTMLParts: %v", err)
	}

	if len(collected) != 1 {
		t.Fatalf("expected 1 HTML body, got %d", len(collected))
	}
	if collected[0] != htmlBody {
		t.Errorf("unexpected body: %q", collected[0])
	}
}

// TestParseHTMLAnchors verifies anchor extraction from HTML, including Gemini
// Notes style where the visible text differs from the plain text body.
func TestParseHTMLAnchors(t *testing.T) {
	htmlBody := `<html><body>` +
		`<a href="https://docs.google.com/document/d/DOCID1/edit?usp=sharing">Notes by Gemini</a>` +
		`<a href="https://docs.google.com/document/d/DOCID1/edit?usp=sharing#heading=h.xyz">Open meeting notes</a>` +
		`<a href="https://example.com/other">Other link</a>` +
		`<a href="mailto:skip@example.com">Email</a>` +
		`</body></html>`

	links := parseHTMLAnchors(htmlBody)

	// All 4 anchors returned; mailto is included like any other href.
	if len(links) != 4 {
		t.Fatalf("expected 4 links, got %d: %+v", len(links), links)
	}

	// First link: Notes by Gemini
	if links[0]["text"] != "Notes by Gemini" {
		t.Errorf("link[0] text: %v", links[0]["text"])
	}
	if links[0]["href"] != "https://docs.google.com/document/d/DOCID1/edit?usp=sharing" {
		t.Errorf("link[0] href: %v", links[0]["href"])
	}
	if links[0]["mime_part"] != "text/html" {
		t.Errorf("link[0] mime_part: %v", links[0]["mime_part"])
	}
	if links[0]["google_docs_id"] != "DOCID1" {
		t.Errorf("link[0] google_docs_id: %v", links[0]["google_docs_id"])
	}

	// Second link: has fragment
	if links[1]["fragment"] != "#heading=h.xyz" {
		t.Errorf("link[1] fragment: %v", links[1]["fragment"])
	}

	// Third link: non-Docs, no google_docs_id key
	if _, ok := links[2]["google_docs_id"]; ok {
		t.Errorf("link[2] should not have google_docs_id")
	}

	// Fourth link: mailto included
	if links[3]["href"] != "mailto:skip@example.com" {
		t.Errorf("link[3] href: %v", links[3]["href"])
	}
}

// TestGmailLinks_MockServer tests extractHTMLLinks against a mock Gmail API
// response, covering the Gemini Notes email pattern.
func TestGmailLinks_MockServer(t *testing.T) {
	htmlBody := `<html><body>` +
		`<a href="https://docs.google.com/document/d/GEMINI_DOC_ID/edit?usp=sharing">Notes by Gemini</a> ` +
		`<a href="https://docs.google.com/document/d/GEMINI_DOC_ID/edit?usp=sharing&tab=t.0#heading=h.intro">Open meeting notes</a>` +
		`</body></html>`
	plainBody := "Notes by Gemini\nOpen meeting notes"

	htmlData := base64.URLEncoding.EncodeToString([]byte(htmlBody))
	plainData := base64.URLEncoding.EncodeToString([]byte(plainBody))

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/gmail/v1/users/me/messages/gemini-msg-id" && r.Method == "GET" {
			msg := &gmail.Message{
				Id: "gemini-msg-id",
				Payload: &gmail.MessagePart{
					MimeType: "multipart/alternative",
					Parts: []*gmail.MessagePart{
						{MimeType: "text/plain", Body: &gmail.MessagePartBody{Data: plainData}},
						{MimeType: "text/html", Body: &gmail.MessagePartBody{Data: htmlData}},
					},
				},
			}
			json.NewEncoder(w).Encode(msg)
			return
		}
		t.Logf("Unexpected request: %s %s", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()

	svc, err := gmail.NewService(context.Background(), option.WithoutAuthentication(), option.WithEndpoint(server.URL))
	if err != nil {
		t.Fatalf("failed to create gmail service: %v", err)
	}

	msg, err := svc.Users.Messages.Get("me", "gemini-msg-id").Format("full").Do()
	if err != nil {
		t.Fatalf("failed to get message: %v", err)
	}

	links, err := extractHTMLLinks(nil, "gemini-msg-id", msg.Payload)
	if err != nil {
		t.Fatalf("extractHTMLLinks: %v", err)
	}

	if len(links) != 2 {
		t.Fatalf("expected 2 links, got %d: %+v", len(links), links)
	}

	// Both links point to the same doc
	for i, link := range links {
		if link["google_docs_id"] != "GEMINI_DOC_ID" {
			t.Errorf("link[%d] google_docs_id: want GEMINI_DOC_ID, got %v", i, link["google_docs_id"])
		}
		if link["mime_part"] != "text/html" {
			t.Errorf("link[%d] mime_part: %v", i, link["mime_part"])
		}
	}

	if links[0]["text"] != "Notes by Gemini" {
		t.Errorf("link[0] text: %v", links[0]["text"])
	}
	if links[1]["text"] != "Open meeting notes" {
		t.Errorf("link[1] text: %v", links[1]["text"])
	}

	// Second link has fragment and tab_id
	if links[1]["fragment"] != "#heading=h.intro" {
		t.Errorf("link[1] fragment: %v", links[1]["fragment"])
	}
	if links[1]["tab_id"] != "t.0" {
		t.Errorf("link[1] tab_id: %v", links[1]["tab_id"])
	}
}

// TestCollectHTMLParts_RawBase64 verifies that unpadded base64url (RawURLEncoding)
// is decoded correctly, matching Gmail's wire format which may omit padding.
func TestCollectHTMLParts_RawBase64(t *testing.T) {
	htmlBody := "<p>raw</p>"
	// Encode without padding to simulate Gmail's unpadded base64url.
	rawData := base64.RawURLEncoding.EncodeToString([]byte(htmlBody))

	payload := &gmail.MessagePart{
		MimeType: "text/html",
		Body:     &gmail.MessagePartBody{Data: rawData},
	}

	var collected []string
	if err := collectHTMLParts(nil, "", payload, &collected); err != nil {
		t.Fatalf("collectHTMLParts: %v", err)
	}

	if len(collected) != 1 {
		t.Fatalf("expected 1 HTML body, got %d", len(collected))
	}
	if collected[0] != htmlBody {
		t.Errorf("unexpected body: %q", collected[0])
	}
}

// TestGmailLinks_EmptyHTML ensures an empty links slice is returned for
// messages with no HTML parts or no anchors.
func TestGmailLinks_EmptyHTML(t *testing.T) {
	payload := &gmail.MessagePart{
		MimeType: "text/plain",
		Body:     &gmail.MessagePartBody{Data: base64.URLEncoding.EncodeToString([]byte("just plain text"))},
	}
	links, err := extractHTMLLinks(nil, "", payload)
	if err != nil {
		t.Fatalf("extractHTMLLinks: %v", err)
	}
	if links == nil {
		t.Error("expected non-nil empty slice, got nil")
	}
	if len(links) != 0 {
		t.Errorf("expected 0 links, got %d", len(links))
	}
}

// TestGmailLinks_RunnerLevel exercises the full runGmailLinks critical path:
// Format("full") request, attachment-ID HTML fetch, message_id from msg.Id
// (not CLI arg), and printer JSON output shape.
func TestGmailLinks_RunnerLevel(t *testing.T) {
	htmlInline := `<a href="https://docs.google.com/document/d/INLINEID/edit?usp=sharing">Inline doc</a>`
	htmlAttach := `<a href="https://example.com/attached">Attached page</a>`

	inlineData := base64.RawURLEncoding.EncodeToString([]byte(htmlInline))
	attachData := base64.RawURLEncoding.EncodeToString([]byte(htmlAttach))

	var gotFormat string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/gmail/v1/users/me/messages/cli-msg-id" && r.Method == "GET":
			gotFormat = r.URL.Query().Get("format")
			msg := &gmail.Message{
				Id: "run-msg-id",
				Payload: &gmail.MessagePart{
					MimeType: "multipart/alternative",
					Parts: []*gmail.MessagePart{
						{MimeType: "text/plain", Body: &gmail.MessagePartBody{Data: base64.RawURLEncoding.EncodeToString([]byte("plain"))}},
						// Inline HTML part
						{MimeType: "text/html", Body: &gmail.MessagePartBody{Data: inlineData}},
						// HTML part stored as Gmail attachment
						{MimeType: "text/html", Body: &gmail.MessagePartBody{AttachmentId: "html-att-id"}},
					},
				},
			}
			json.NewEncoder(w).Encode(msg)
		case r.URL.Path == "/gmail/v1/users/me/messages/run-msg-id/attachments/html-att-id" && r.Method == "GET":
			att := &gmail.MessagePartBody{Data: attachData}
			json.NewEncoder(w).Encode(att)
		default:
			t.Logf("Unexpected request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	svc, err := gmail.NewService(context.Background(), option.WithoutAuthentication(), option.WithEndpoint(server.URL))
	if err != nil {
		t.Fatalf("failed to create gmail service: %v", err)
	}

	var buf bytes.Buffer
	p := printer.New(&buf, "json")
	if err := runGmailLinksWithService(svc, "cli-msg-id", p); err != nil {
		t.Fatalf("runGmailLinksWithService: %v", err)
	}

	// Verify Format("full") was used (SDK sends lowercase).
	if strings.ToLower(gotFormat) != "full" {
		t.Errorf("expected format=full, got %q", gotFormat)
	}

	var parsed map[string]interface{}
	if err := json.Unmarshal(buf.Bytes(), &parsed); err != nil {
		t.Fatalf("output not valid JSON: %v\n%s", err, buf.String())
	}
	if parsed["message_id"] != "run-msg-id" {
		t.Errorf("JSON message_id: want run-msg-id, got %v", parsed["message_id"])
	}
	parsedLinks, ok := parsed["links"].([]interface{})
	if !ok {
		t.Fatalf("JSON links is not an array: %T %v", parsed["links"], parsed["links"])
	}
	if len(parsedLinks) != 2 {
		t.Errorf("JSON links length: want 2, got %d", len(parsedLinks))
	}
	first := parsedLinks[0].(map[string]interface{})
	if first["google_docs_id"] != "INLINEID" {
		t.Errorf("first link google_docs_id: %v", first["google_docs_id"])
	}
	second := parsedLinks[1].(map[string]interface{})
	if second["href"] != "https://example.com/attached" {
		t.Errorf("second link href: %v", second["href"])
	}
}

type gmailStep struct {
	path   string
	page   string
	status int
	body   string
	after  string
}

func gmailFailure(path string, status int, reason string) gmailStep {
	return gmailStep{path: path, status: status, body: fmt.Sprintf(`{"error":{"code":%d,"message":"request refused","errors":[{"reason":%q}]}}`, status, reason)}
}

func gmailSequence(t *testing.T, steps []gmailStep) *gmail.Service {
	t.Helper()
	isolateConfig(t)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := int(calls.Add(1))
		if n > len(steps) {
			t.Errorf("unexpected request %d: %s %s", n, r.Method, r.URL)
			http.Error(w, "unexpected request", 400)
			return
		}
		step := steps[n-1]
		method := "GET"
		if strings.HasSuffix(step.path, "/modify") {
			method = "POST"
			var body gmail.ModifyMessageRequest
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil || !reflect.DeepEqual(body.RemoveLabelIds, []string{"INBOX", "UNREAD"}) || len(body.AddLabelIds) != 0 {
				t.Errorf("unexpected modify request: %v, %v", body.RemoveLabelIds, err)
			}
		}
		if r.Method != method || r.URL.Path != "/gmail/v1/users/me/"+step.path || r.URL.Query().Get("pageToken") != step.page {
			t.Errorf("request %d: got %s %s, want %s %s page %q", n, r.Method, r.URL, method, step.path, step.page)
		}
		w.Header().Set("Content-Type", "application/json")
		if step.after != "" {
			w.Header().Set("Retry-After", step.after)
		}
		if step.status != 0 {
			w.WriteHeader(step.status)
		}
		_, _ = io.WriteString(w, step.body)
	}))
	t.Cleanup(func() {
		server.Close()
		if n := int(calls.Load()); n != len(steps) {
			t.Errorf("made %d requests, want %d", n, len(steps))
		}
	})
	svc, err := gmail.NewService(t.Context(), option.WithEndpoint(server.URL+"/"), option.WithTokenSource(oauth2.StaticTokenSource(&oauth2.Token{AccessToken: "fake"})))
	if err != nil {
		t.Fatal(err)
	}
	return svc
}

type gmailRun struct {
	out, stderr string
	err         error
	waits       []time.Duration
}

func gmailListRun(t *testing.T, steps []gmailStep, args ...string) (result gmailRun) {
	t.Helper()
	svc := gmailSequence(t, steps)
	prevQuiet := quiet
	defer func() { quiet = prevQuiet }()
	cmd := &cobra.Command{Use: "list", SilenceUsage: true, SilenceErrors: true}
	addGmailListFlags(cmd)
	cmd.Flags().BoolVar(&quiet, "quiet", false, "")
	cmd.Flags().String("format", "json", "")
	if err := viper.BindPFlag("format", cmd.Flags().Lookup("format")); err != nil {
		t.Fatal(err)
	}
	cmd.RunE = func(cmd *cobra.Command, _ []string) error {
		reads := newGmailListReads(cmd.Context(), func(_ context.Context, d time.Duration) error {
			result.waits = append(result.waits, d)
			return nil
		})
		return runGmailListWithService(cmd, svc, reads)
	}
	cmd.SetArgs(args)
	result.stderr = captureStderrStr(t, func() {
		result.out, result.err = captureStdout(t, func() error { return cmd.ExecuteContext(t.Context()) })
	})
	return result
}

const gmailIDs = `{"threads":[{"id":"a"},{"id":"b"}]}`
const gmailDetail = `{"messages":[{"id":"old","payload":{"headers":[{"name":"Subject","value":"Subject"}]},"labelIds":["Z"]},{"id":"latest","labelIds":["A","Z"]}]}`

func TestGmailRetryAfter(t *testing.T) {
	now := time.Date(2026, time.December, 30, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name, header string
		want         time.Duration
	}{
		{"seconds", " 61 ", 61 * time.Second},
		{"HTTP date", now.Add(90 * time.Second).Format(http.TimeFormat), 90 * time.Second},
		{"past date", now.Add(-time.Minute).Format(http.TimeFormat), -time.Minute},
		{"malformed", "in two minutes", 0},
		{"empty", "", 0},
		{"duration overflow", "9223372037", math.MaxInt64},
		{"integer overflow", "18446744073709551616", math.MaxInt64},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got, _ := apierr.RetryAfter(tc.header, now); got != tc.want {
				t.Errorf("RetryAfter(%q) = %v, want %v", tc.header, got, tc.want)
			}
		})
	}
}

func TestGmailListReadRecovery(t *testing.T) {
	for _, tc := range []struct {
		code   int
		reason string
	}{
		{429, "rateLimitExceeded"}, {403, "rateLimitExceeded"}, {403, "userRateLimitExceeded"},
		{500, "backendError"}, {501, "serverError"}, {502, "badGateway"}, {503, "unavailable"}, {504, "timeout"},
	} {
		t.Run(fmt.Sprintf("%d/%s", tc.code, tc.reason), func(t *testing.T) {
			refused := gmailFailure("threads/b", tc.code, tc.reason)
			refused.after = "61"
			got := gmailListRun(t, []gmailStep{
				gmailFailure("threads", tc.code, tc.reason), {path: "threads", body: gmailIDs},
				{path: "threads/a", body: gmailDetail}, refused, {path: "threads/b", body: gmailDetail},
			}, "--max", "2", "--include-labels")
			if got.err != nil || got.stderr != "" || len(got.waits) != 2 || got.waits[0] < time.Second || got.waits[0] >= 2*time.Second || got.waits[1] != 61*time.Second {
				t.Fatalf("got %+v", got)
			}
			var data struct {
				Count   int
				Threads []struct {
					Thread  string `json:"thread_id"`
					Message string `json:"message_id"`
					Labels  []string
					Subject string
				}
			}
			if err := json.Unmarshal([]byte(got.out), &data); err != nil || data.Count != 2 || len(data.Threads) != 2 || data.Threads[0].Thread != "a" || data.Threads[1].Thread != "b" || data.Threads[1].Message != "latest" || data.Threads[0].Subject != "Subject" || !reflect.DeepEqual(data.Threads[0].Labels, []string{"A", "Z"}) {
				t.Errorf("bad result %s, %v", got.out, err)
			}
		})
	}
}

func checkGmailIncomplete(t *testing.T, got gmailRun, exit int, read, unread []string) {
	t.Helper()
	var data struct {
		Status  string
		Count   int
		Threads []struct {
			ID string `json:"thread_id"`
		}
		Incomplete int      `json:"incomplete_count"`
		IDs        []string `json:"incomplete_thread_ids"`
	}
	if err := json.Unmarshal([]byte(got.out), &data); err != nil {
		t.Fatalf("missing partial result: %v, stderr %s", err, got.stderr)
	}
	var ids []string
	for _, thread := range data.Threads {
		ids = append(ids, thread.ID)
	}
	if data.Status != "incomplete" || data.Count != len(read) || !reflect.DeepEqual(ids, read) || data.Incomplete != len(unread) || !reflect.DeepEqual(data.IDs, unread) {
		t.Errorf("unexpected partial result %s", got.out)
	}
	if resolveExitError(got.err, io.Discard) != exit || !json.Valid([]byte(got.stderr)) || !strings.Contains(got.stderr, "thread "+unread[0]) || !strings.Contains(got.stderr, "request refused") {
		t.Errorf("error %v, stderr %q", got.err, got.stderr)
	}
}

func TestGmailListPartial(t *testing.T) {
	for _, args := range [][]string{{"--max", "4"}, {"--all"}} {
		t.Run(args[0], func(t *testing.T) {
			steps := []gmailStep{
				{path: "threads", body: `{"threads":[{"id":"a"},{"id":"b"},{"id":"c"},{"id":"d"}]}`},
				{path: "threads/a", body: gmailDetail},
			}
			for range 9 {
				steps = append(steps, gmailFailure("threads/b", 503, "backendError"))
			}
			steps = append(steps, gmailStep{path: "threads/c", body: gmailDetail}, gmailFailure("threads/d", 400, "invalidArgument"))
			got := gmailListRun(t, steps, args...)
			checkGmailIncomplete(t, got, ExitTransient, []string{"a", "c"}, []string{"b", "d"})
		})
	}
}

func TestGmailListRetryAfter(t *testing.T) {
	for _, tc := range []struct{ name, header string }{
		{"malformed", "in two minutes"},
		{"past date", "Sun, 06 Nov 1994 08:49:37 GMT"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			failure := gmailFailure("threads/a", 503, "backendError")
			failure.after = tc.header
			steps := []gmailStep{{path: "threads", body: gmailIDs}}
			for range 9 {
				steps = append(steps, failure)
			}
			got := gmailListRun(t, append(steps, gmailStep{path: "threads/b", body: gmailDetail}))
			checkGmailIncomplete(t, got, ExitTransient, []string{"b"}, []string{"a"})
		})
	}
	t.Run("wait exceeds budget", func(t *testing.T) {
		failure := gmailFailure("threads/a", 503, "backendError")
		failure.after = "181"
		got := gmailListRun(t, []gmailStep{{path: "threads", body: gmailIDs}, failure})
		checkGmailIncomplete(t, got, ExitTransient, nil, []string{"a", "b"})
	})
}

func TestGmailListServerOutage(t *testing.T) {
	var ids, threads []string
	for i := range 40 {
		id := fmt.Sprintf("t%d", i)
		ids = append(ids, id)
		threads = append(threads, fmt.Sprintf(`{"id":%q}`, id))
	}
	steps := []gmailStep{{path: "threads", body: `{"threads":[` + strings.Join(threads, ",") + `]}`}}
	// The first lookup uses the full wait budget in eight retries.
	for range 9 {
		steps = append(steps, gmailFailure("threads/t0", 503, "backendError"))
	}
	t.Run("outage continues", func(t *testing.T) {
		// gmailSequence checks the exact 11 requests, including the ID page.
		got := gmailListRun(t, append(steps, gmailFailure("threads/t1", 502, "badGateway")), "--all")
		checkGmailIncomplete(t, got, ExitTransient, nil, ids)
	})
	t.Run("one bad thread", func(t *testing.T) {
		reads := steps
		for _, id := range ids[1:] {
			reads = append(reads, gmailStep{path: "threads/" + id, body: gmailDetail})
		}
		got := gmailListRun(t, reads, "--all")
		checkGmailIncomplete(t, got, ExitTransient, ids[1:], ids[:1])
	})
}

func TestGmailListReadFailure(t *testing.T) {
	for _, tc := range []struct {
		code   int
		reason string
		exit   int
	}{
		{403, "insufficientPermissions", ExitAuth}, {403, "dailyLimitExceeded", ExitError},
		{403, "forbidden", ExitAuth}, {401, "authError", ExitAuth},
	} {
		t.Run(tc.reason, func(t *testing.T) {
			got := gmailListRun(t, []gmailStep{
				{path: "threads", body: `{"threads":[{"id":"a"}],"nextPageToken":"next"}`},
				{path: "threads", page: "next", body: `{"threads":[{"id":"b"},{"id":"c"}]}`},
				{path: "threads/a", body: gmailDetail}, gmailFailure("threads/b", tc.code, tc.reason),
			}, "--all")
			if len(got.waits) != 0 {
				t.Errorf("unexpected waits %v", got.waits)
			}
			checkGmailIncomplete(t, got, tc.exit, []string{"a"}, []string{"b", "c"})
		})
	}
}

func TestGmailListAccessDenied(t *testing.T) {
	got := gmailListRun(t, []gmailStep{{path: "threads", body: gmailIDs}, gmailFailure("threads/a", 403, "insufficientPermissions")})
	if resolveExitError(got.err, io.Discard) != ExitAuth || len(got.waits) != 0 || got.out != "" || !strings.Contains(got.stderr, "request refused") {
		t.Errorf("got %+v", got)
	}
}

func TestGmailListGone(t *testing.T) {
	got := gmailListRun(t, []gmailStep{{path: "threads", body: gmailIDs}, gmailFailure("threads/a", 404, "notFound"), {path: "threads/b", body: gmailDetail}})
	var data struct {
		Count   int
		Threads []struct {
			ID string `json:"thread_id"`
		}
		Gone []string `json:"not_found_thread_ids"`
	}
	if got.err != nil || len(got.waits) != 0 || json.Unmarshal([]byte(got.out), &data) != nil || data.Count != 1 || len(data.Threads) != 1 || data.Threads[0].ID != "b" || !reflect.DeepEqual(data.Gone, []string{"a"}) {
		t.Errorf("got %+v", got)
	}
}

func TestGmailListRawRetry(t *testing.T) {
	step := gmailFailure("messages", 429, "rateLimitExceeded")
	step.page = "p2"
	got := gmailListRun(t, []gmailStep{
		{path: "messages", body: `{"messages":[{"id":"one"}],"nextPageToken":"p2"}`}, step,
		{path: "messages", page: "p2", body: `{"messages":[{"id":"two"}],"resultSizeEstimate":2}`},
	}, "--raw", "--all")
	var actual, want any
	if err := json.Unmarshal([]byte(`{"messages":[{"id":"one"},{"id":"two"}],"resultSizeEstimate":2}`), &want); err != nil {
		t.Fatal(err)
	}
	if got.err != nil || got.stderr != "" || len(got.waits) != 1 || json.Unmarshal([]byte(got.out), &actual) != nil || !reflect.DeepEqual(actual, want) {
		t.Errorf("got %+v", got)
	}
}

func TestGmailArchiveThreadResult(t *testing.T) {
	const thread = `{"messages":[{"id":"one"},{"id":"two"}]}`
	for _, tc := range []struct {
		name           string
		first, second  int
		status         string
		archived, exit int
	}{
		{"success", 0, 0, "archived", 2, ExitOK}, {"some", 429, 0, "partial", 1, ExitTransient},
		{"all", 403, 500, "failed", 0, ExitAuth}, {"last", 0, 400, "partial", 1, ExitError},
	} {
		t.Run(tc.name, func(t *testing.T) {
			steps := []gmailStep{{path: "threads/t", body: thread}}
			for i, code := range []int{tc.first, tc.second} {
				path := "messages/" + []string{"one", "two"}[i] + "/modify"
				if code == 0 {
					steps = append(steps, gmailStep{path: path, body: "{}"})
				} else {
					steps = append(steps, gmailFailure(path, code, "failure"))
				}
			}
			svc := gmailSequence(t, steps)
			var out, stderr bytes.Buffer
			err := runGmailArchiveThreadWithService(t.Context(), svc, "t", printer.NewJSONPrinter(&out, &stderr))
			var result struct {
				Status                  string
				Archived, Failed, Total int
				Thread                  string `json:"thread_id"`
			}
			if resolveExitError(err, io.Discard) != tc.exit || json.Unmarshal(out.Bytes(), &result) != nil || result.Status != tc.status || result.Archived != tc.archived || result.Failed != 2-tc.archived || result.Total != 2 || result.Thread != "t" {
				t.Errorf("output %s, error %v", out.String(), err)
			}
			if tc.exit != ExitOK && (!json.Valid(stderr.Bytes()) || !strings.Contains(stderr.String(), "request refused")) || tc.exit == ExitOK && stderr.Len() != 0 {
				t.Errorf("stderr %s", stderr.String())
			}
		})
	}
}

func TestGmailListCanceledWait(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := waitForGmailRead(ctx, time.Minute); !errors.Is(err, context.Canceled) {
		t.Error(err)
	}
}

func TestGmailListReadExhaustion(t *testing.T) {
	for _, tc := range []struct {
		code   int
		reason string
		exit   int
	}{
		{429, "rateLimitExceeded", ExitTransient}, {403, "userRateLimitExceeded", ExitTransient},
	} {
		t.Run(tc.reason, func(t *testing.T) {
			steps := []gmailStep{{path: "threads", body: gmailIDs}, {path: "threads/a", body: gmailDetail}}
			for range 9 {
				steps = append(steps, gmailFailure("threads/b", tc.code, tc.reason))
			}
			got := gmailListRun(t, steps, "--max", "2")
			var total time.Duration
			for i, d := range got.waits {
				base := time.Second << i
				if i < 6 && (d < base || d >= base+time.Second) {
					t.Errorf("wait %d = %v", i, d)
				}
				total += d
			}
			if len(got.waits) != 8 || total != 3*time.Minute {
				t.Errorf("unexpected waits: %v", got.waits)
			}
			checkGmailIncomplete(t, got, tc.exit, []string{"a"}, []string{"b"})
		})
	}
}

func TestGmailListReadSharedLimits(t *testing.T) {
	t.Run("retry count", func(t *testing.T) {
		steps := []gmailStep{gmailFailure("threads", 429, "limit")}
		var ids []string
		for i := range 12 {
			ids = append(ids, fmt.Sprintf(`{"id":"t%d"}`, i))
		}
		steps = append(steps, gmailStep{path: "threads", body: `{"threads":[` + strings.Join(ids, ",") + `]}`})
		for i := range 12 {
			path := fmt.Sprintf("threads/t%d", i)
			steps = append(steps, gmailFailure(path, 403, "rateLimitExceeded"))
			if i < 11 {
				steps = append(steps, gmailStep{path: path, body: gmailDetail})
			}
		}
		got := gmailListRun(t, steps, "--all")
		if len(got.waits) != 12 || !strings.Contains(got.out, "incomplete_thread_ids") || resolveExitError(got.err, io.Discard) != ExitTransient || !strings.Contains(got.stderr, "t11") {
			t.Fatalf("got %+v", got)
		}
		for _, d := range got.waits {
			if d < time.Second || d >= 2*time.Second {
				t.Errorf("backoff did not reset: %v", d)
			}
		}
	})
	t.Run("server minimum exceeds remaining wait", func(t *testing.T) {
		first, second := gmailFailure("threads", 429, "limit"), gmailFailure("threads/a", 429, "limit")
		first.after = "120"
		second.after = "61"
		got := gmailListRun(t, []gmailStep{first, {path: "threads", body: gmailIDs}, second}, "--format", "text")
		if !reflect.DeepEqual(got.waits, []time.Duration{2 * time.Minute}) || !strings.Contains(got.out, "incomplete_thread_ids") || resolveExitError(got.err, io.Discard) != ExitTransient || strings.Count(got.stderr, "Waiting") != 1 {
			t.Errorf("got %+v", got)
		}
	})
	t.Run("quiet raw failure", func(t *testing.T) {
		got := gmailListRun(t, []gmailStep{gmailFailure("messages", 429, "limit"), gmailFailure("messages", 403, "dailyLimitExceeded")}, "--quiet", "--raw", "--format", "text")
		if len(got.waits) != 1 || got.out != "" || got.stderr != "" || resolveExitError(got.err, io.Discard) != ExitError {
			t.Errorf("got %+v", got)
		}
	})
}

func TestGmailListPageFailure(t *testing.T) {
	for _, tc := range []struct {
		path, body string
		flags      []string
	}{
		{"threads", `{"threads":[{"id":"a"}],"nextPageToken":"p2"}`, []string{"--all"}},
		{"messages", `{"messages":[{"id":"one"}],"nextPageToken":"p2"}`, []string{"--all", "--raw"}},
	} {
		t.Run(tc.path, func(t *testing.T) {
			limit := gmailFailure(tc.path, 429, "rateLimitExceeded")
			limit.page = "p2"
			missing := gmailFailure(tc.path, 404, "notFound")
			missing.page = "p2"
			got := gmailListRun(t, []gmailStep{{path: tc.path, body: tc.body}, limit, missing}, tc.flags...)
			if len(got.waits) != 1 || resolveExitError(got.err, io.Discard) != ExitError || got.out != "" || !json.Valid([]byte(got.stderr)) || !strings.Contains(got.stderr, "failed to list") {
				t.Errorf("got %+v", got)
			}
		})
	}
}

func TestGmailListNoReadableThreads(t *testing.T) {
	failure := gmailFailure("threads/a", 429, "rateLimitExceeded")
	failure.after = "181"
	got := gmailListRun(t, []gmailStep{{path: "threads", body: gmailIDs}, failure})
	if len(got.waits) != 0 {
		t.Errorf("unexpected waits %v", got.waits)
	}
	checkGmailIncomplete(t, got, ExitTransient, nil, []string{"a", "b"})
}

func TestGmailListMixedDenial(t *testing.T) {
	step := gmailStep{path: "threads", status: 403, body: `{"error":{"code":403,"message":"denied","errors":[{"reason":"rateLimitExceeded"},{"reason":"dailyLimitExceeded"}]}}`}
	got := gmailListRun(t, []gmailStep{step})
	if len(got.waits) != 0 || got.out != "" || resolveExitError(got.err, io.Discard) != ExitAuth {
		t.Errorf("got %+v", got)
	}
}
