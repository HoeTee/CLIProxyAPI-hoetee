package management

import (
	"errors"
	"strings"

	codexauth "github.com/router-for-me/CLIProxyAPI/v7/internal/auth/codex"
	coreauth "github.com/router-for-me/CLIProxyAPI/v7/sdk/cliproxy/auth"
)

type codexOAuthIdentity struct{ Workspace, Member, MemberSource string }

func savedCodexOAuthIdentity(auth *coreauth.Auth) (codexOAuthIdentity, error) {
	var identity codexOAuthIdentity
	if auth == nil {
		return identity, errors.New("OAuth identity is pending confirmation")
	}
	token, _ := auth.Metadata["id_token"].(string)
	claims, err := codexauth.ParseJWTToken(token)
	if err != nil {
		return identity, errors.New("OAuth workspace and member identity are pending confirmation; authorize this connection again")
	}
	identity.Workspace = strings.TrimSpace(claims.CodexAuthInfo.ChatgptAccountID)
	if account, _ := auth.Metadata["account_id"].(string); account != "" && strings.TrimSpace(account) != identity.Workspace {
		return identity, errors.New("OAuth workspace identity does not match the saved account")
	}
	switch {
	case strings.TrimSpace(claims.CodexAuthInfo.ChatgptUserID) != "":
		identity.Member, identity.MemberSource = strings.TrimSpace(claims.CodexAuthInfo.ChatgptUserID), "chatgpt_user_id"
	case strings.TrimSpace(claims.CodexAuthInfo.UserID) != "":
		identity.Member, identity.MemberSource = strings.TrimSpace(claims.CodexAuthInfo.UserID), "user_id"
	default:
		identity.Member, identity.MemberSource = strings.TrimSpace(claims.Sub), "sub"
	}
	if identity.Workspace == "" || identity.Member == "" {
		return identity, errors.New("OAuth workspace and member identity are pending confirmation; authorize this connection again")
	}
	return identity, nil
}
