package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
)

// Profile UI delegates only the ordinary data operations of Desktop. Settings,
// keys, vault, access management, agents, modules and scripts use other paths.
func profileRoute(method, path string) bool {
	switch method {
	case http.MethodGet:
		switch path {
		case "/api/ui", "/api/desk/agenda":
			return true
		}
		part := strings.Split(path, "/")
		if len(part) < 4 || part[0] != "" || part[1] != "api" {
			return false
		}
		for _, segment := range part[3:] {
			if segment == "" || segment == "." || segment == ".." {
				return false
			}
		}
		switch part[2] {
		case "files":
			return len(part) == 4
		case "meeting-file":
			return len(part) == 5
		case "mail-drafts", "mail-incoming":
			return len(part) == 6 && part[4] == "files"
		}
	case http.MethodPost:
		switch path {
		case "/api/action", "/api/files", "/api/tasks/quick", openSpecTaskPath, "/api/desk/assist":
			return true
		}
	}
	return false
}

func profileAllowed(method string, u *url.URL, body []byte) bool {
	if u == nil || u.Host != "" || u.Scheme != "" || u.User != nil || u.Fragment != "" ||
		u.RawPath != "" || strings.ContainsAny(u.Path, "\\?#\r\n") || !profileRoute(method, u.Path) {
		return false
	}
	query, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return false
	}
	for key, values := range query {
		if len(values) != 1 || !profileQueryKey(u.Path, key) {
			return false
		}
	}
	switch u.Path {
	case "/api/ui":
		return profileRemoteUI(query.Get("screen"))
	case "/api/action":
		req, ok := profileAction(body)
		return ok && profileDataActionRequest(req)
	case openSpecTaskPath:
		_, ok := readOpenSpecTask(bytes.NewReader(body))
		return ok
	case "/api/desk/assist":
		var req deskQuestion
		if json.Unmarshal(body, &req) != nil {
			return false
		}
		switch req.Op {
		case "sender_photo", "sender_contact", "accounts", "exchange", "schedule", "people", "availability",
			"search", "wiki_document", "wiki_diagram", "wiki_diagram_edit", "wiki_compare", "wiki_shorten", "wiki_clarify",
			"check", "draft", "plan", "summary", "reply":
			return true
		}
		return false
	}
	return true
}

func profileQueryKey(path, key string) bool {
	switch path {
	case "/api/ui":
		return key == "screen" || key == "filter" || key == "search" || key == "limit"
	case "/api/desk/agenda":
		return key == "tz" || key == "date"
	default:
		return key == "part" && strings.HasPrefix(path, "/api/mail-incoming/")
	}
}

func profileScreen(screen string) bool {
	screen, _ = splitHighlight(screen)
	if isProjectSecretsScreen(screen) || len(screen) > 3072 || strings.ContainsAny(screen, "\x00\r\n") {
		return false
	}
	switch baseScreen(screen) {
	case "", "ask", "chats", "tasks", "tasks:personal", "inbox", "files", "agenda", "senders", "digest:groups", "notifications", "notify":
		return true
	}
	for _, prefix := range []string{"chat:", "msg:", "calendar:", mailClientScreen} {
		if strings.HasPrefix(screen, prefix) {
			return true
		}
	}
	return screen == "calendar"
}

func profileLocalScreen(screen string) bool {
	screen, _ = splitHighlight(screen)
	return screen == "settings" || baseScreen(screen) == agentsScreen || isModelControlScreen(screen)
}

func profileAction(body []byte) (actionRequest, bool) {
	var req actionRequest
	// Use the same JSON field representation as handleAction.
	err := json.Unmarshal(bytes.TrimSpace(body), &req)
	return req, err == nil && req.Action != ""
}

func profileLocalAction(body []byte) bool {
	req, ok := profileAction(body)
	return ok && profileLocalActionRequest(req)
}

func profileLocalActionRequest(req actionRequest) bool {
	if req.Screen == folderMemoryCopyScreen {
		switch req.Action {
		case folderMemorySendOn, folderMemorySendOff, folderMemoryReceiveOn, folderMemoryReceiveOff:
			return true
		}
	}
	if !profileLocalScreen(req.Screen) {
		return false
	}
	switch req.Action {
	case profileMemorySendOn, profileMemorySendOff, "space_profile_select", "space_full_profile_enable", "space_full_profile_disable", "space_reset_permissions", "space_pair_device",
		"set_federation", "fed1_newgroup", "fed1_invite", "fed1_join", "fed1_confirm",
		"fed1_withdraw", "fed1_revoke", "fed1_ping", "set_agenda_profile", "set_agenda_timing",
		"copy_root_fp", "invite_agent", "drop_invite", "revoke_agent", "accept_agent_fp", "forget_agent",
		"allow_agent", "check_agent", "set_agent_off_notify", "personal_sync_on", "personal_sync_off",
		"profile_mail_gmail", "profile_mail_transfer_headers":
		return true
	}
	return isModelControlScreen(req.Screen) && strings.HasPrefix(req.Action, modelControlActionPrefix)
}

func profileDataActionRequest(req actionRequest) bool {
	if !profileScreen(req.Screen) {
		return false
	}
	if req.Action == "notify_state" {
		_, state := splitTarget(req.Target)
		return state == "done" || state == "open"
	}
	return profileDataAction(req.Action)
}

func profileDataAction(action string) bool {
	switch action {
	case "new_chat", "send_message", "thread_from_msg", "set_chat_model", "set_chat_effort",
		"rename_chat", "stop_chat", "delete_chat", "attach_file", "delete_file":
		return true
	case "personal_save", "personal_project", "personal_finish", "personal_reopen", "personal_delete",
		"personal_signal_stop", "personal_signal_later", "desk_wiki_save", "desk_wiki_delete",
		"knowledge_project_file", "knowledge_project_query", "knowledge_filters", "knowledge_linkpage",
		"knowledge_linktask", "knowledge_edge", "knowledge_unlink", "knowledge_unedge",
		"knowledge_today", "knowledge_todo", "knowledge_working", "knowledge_done", "knowledge_toggle",
		"knowledge_copy", "knowledge_convert", "knowledge_compare", "knowledge_restore", "knowledge_extract":
		return true
	case "mail_sent_verify", "mail_sent_copy", "mail_client_flag", "mail_client_move", "mail_draft_save",
		"mail_draft_send", "mail_draft_delete", "confirm_spam", "confirm_spam_except", "not_spam",
		"not_spam_sender", "confirm_spam_sender", "msg_chat", "refresh", "reply_msg", "snooze_msg",
		"desk_dismiss_cancellation", "desk_invitation_reply", "desk_transfer_meeting", "desk_load_images",
		"desk_mail_link", "desk_mail_unlink",
		"desk_refresh_mail", "desk_refresh_exchange", "desk_refresh_folders",
		"attach_task", "toggle_mail_task", "detach_task":
		return true
	case "calendar_save", "calendar_delete", "calendar_copy", "calendar_day_plan", "calendar_people",
		"calendar_attendees", "calendar_availability", "calendar_exchange_sources",
		"desk_calendar_move", "desk_calendar_color", "desk_calendar_delete", "desk_calendar_links", "desk_calendar_shift",
		"notify_chat", "notify_snooze", "notify_undo", "notify_mute", "notify_unmute":
		return true
	}
	return false
}
