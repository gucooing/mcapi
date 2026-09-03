package types

type RefreshTokenData struct {
	UserID       int64  `json:"user_id"`
	TokenVersion int64  `json:"token_version"`
	SessionID    string `json:"session_id"`
}
