package api

// profileMenuContext marks local documents whose menu will still navigate
// under the selected remote profile. Delegated documents already know this
// from their authenticated peer context.
type profileMenuContext struct{}

func profileLocalUI(screen string) bool {
	return profileLocalScreen(screen) || screen == localCodeMemoryScreen
}

func profileRemoteUI(screen string) bool {
	return profileScreen(screen) || screen == "memory"
}

func profileMenuAllowsScreen(screen string) bool {
	return screen != "" && (profileRemoteUI(screen) || profileLocalUI(screen))
}

func profileMenu(screens []Screen) []Screen {
	if len(screens) == 0 {
		return nil
	}
	out := make([]Screen, 0, len(screens))
	for _, item := range screens {
		item.Children = profileMenu(item.Children)
		if !profileMenuAllowsScreen(item.ID) {
			// A heading can group reachable destinations under an unavailable
			// parent. Keep the destinations without offering the denied link.
			out = append(out, item.Children...)
			continue
		}
		if item.Add != nil && !profileMenuAllowsAction(item.ID, *item.Add) {
			item.Add = nil
		}
		out = append(out, item)
	}
	return out
}

func profileMenuAllowsAction(screen string, a Action) bool {
	if a.Action == "$goto" {
		return profileMenuAllowsScreen(a.Target)
	}
	if screen == folderMemoryCopyScreen && a.Action == "$copy" {
		return true
	}
	req := actionRequest{Screen: screen, Action: a.Action, Target: a.Target}
	return profileLocalActionRequest(req) || profileDataActionRequest(req)
}
