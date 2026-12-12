package skill

type ScopeReq struct {
	ProjectID string `form:"project_id" binding:"max=64"`
}

type EffectiveReq struct {
	ScopeReq
	ConversationID string `form:"conversation_id" binding:"max=64"`
}

type IDReq struct {
	ID string `uri:"id" binding:"required,len=43"`
}

type StateReq struct {
	Enabled *bool `json:"enabled" binding:"required"`
}

type CreateReq struct {
	Operation   string `json:"operation" binding:"required,oneof=create copy"`
	Source      string `json:"source" binding:"required,oneof=user project"`
	ProjectID   string `json:"project_id,omitempty" binding:"max=64"`
	SourceID    string `json:"source_id,omitempty" binding:"omitempty,len=43"`
	Name        string `json:"name,omitempty" binding:"max=64"`
	Description string `json:"description,omitempty" binding:"max=1024"`
	Body        string `json:"body,omitempty" binding:"max=65536"`
}

type Candidate struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Source      string `json:"source" enums:"project,user,shared"`
	RelativeDir string `json:"relative_dir"`
}

type Item struct {
	Candidate
	ProjectID  string      `json:"project_id,omitempty"`
	Enabled    bool        `json:"enabled"`
	Status     string      `json:"status" enums:"active,disabled,shadowed,invalid"`
	Diagnostic *Diagnostic `json:"diagnostic,omitempty"`
	ShadowedBy *Candidate  `json:"shadowed_by,omitempty"`
	Fallback   *Candidate  `json:"fallback,omitempty"`
	CanDelete  bool        `json:"can_delete"`
}

type Diagnostic struct {
	Source  string `json:"source" enums:"project,user,shared"`
	Root    string `json:"root"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

type ListResp struct {
	Items       []Item       `json:"items"`
	Diagnostics []Diagnostic `json:"diagnostics"`
}

type EffectiveResp struct {
	Items       []Candidate  `json:"items"`
	Diagnostics []Diagnostic `json:"diagnostics"`
}

type DetailResp struct {
	Item
	Revision string `json:"revision"`
	Document string `json:"document,omitempty"`
}

type DeleteResp struct {
	Removed       bool `json:"removed"`
	CleanupFailed bool `json:"cleanup_failed,omitempty"`
}

type ConversationItem struct {
	Candidate
	Enabled                bool `json:"enabled"`
	DisabledInConversation bool `json:"disabled_in_conversation"`
	Effective              bool `json:"effective"`
}
type ConversationSkills struct {
	Items       []ConversationItem `json:"items"`
	Revision    int64              `json:"revision"`
	Diagnostics []Diagnostic       `json:"diagnostics"`
}
type ConversationChange struct {
	Disabled *bool  `json:"disabled_in_conversation" binding:"required"`
	Revision *int64 `json:"revision" binding:"required,gte=0"`
}
