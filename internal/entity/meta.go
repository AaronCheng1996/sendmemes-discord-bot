package entity

// AppMeta describes what this build offers: the lists the dashboard renders
// its menus and hints from, instead of keeping copies that drift.
type AppMeta struct {
	SendModes       []SendModeSpec       `json:"send_modes"`
	Triggers        []TriggerSpec        `json:"triggers"`
	Selections      []SelectionSpec      `json:"selections"`
	CaptionTokens   []CaptionToken       `json:"caption_tokens"`
	CaptionContexts []CaptionContextSpec `json:"caption_contexts"`
	Displays        []DisplaySpec        `json:"displays"`
	APIScopes       []APIScopeSpec       `json:"api_scopes"`
	EventTypes      []EventSpec          `json:"event_types"`
}

// Meta returns the build's AppMeta.
func Meta() AppMeta {
	return AppMeta{
		SendModes:       SendModes(),
		Triggers:        Triggers(),
		Selections:      Selections(),
		CaptionTokens:   CaptionTokens(),
		CaptionContexts: CaptionContexts(),
		Displays:        Displays(),
		APIScopes:       APIScopes(),
		EventTypes:      EventTypes(),
	}
}
