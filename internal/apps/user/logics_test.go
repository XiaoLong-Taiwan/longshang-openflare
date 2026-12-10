// Copyright 2026 Arctel.net
// SPDX-License-Identifier: AGPL-3.0-only

package user

import (
	"context"
	"testing"

	"github.com/Rain-kl/OpenFlare/internal/controlplane/identity"
	"github.com/Rain-kl/OpenFlare/internal/infra/config"
	db "github.com/Rain-kl/OpenFlare/internal/infra/persistence"
	"github.com/Rain-kl/OpenFlare/internal/testhelper"
	"github.com/stretchr/testify/require"
)

func TestLoginEmailScopeUsesSessionSecret(t *testing.T) {
	originalSecret := config.Config.App.SessionSecret
	t.Cleanup(func() { config.Config.App.SessionSecret = originalSecret })
	account := identity.User{ID: 224, Email: "codeduser@example.com", Password: "fixture-password-state"}

	config.Config.App.SessionSecret = "login-scope-fixture-key-before-rotation"
	scope := loginEmailScope(&account)
	require.Regexp(t, `^\{224\}:[0-9a-f]{64}$`, scope)
	require.Equal(t, scope, loginEmailScope(&account))

	config.Config.App.SessionSecret = "login-scope-fixture-key-after-rotation"
	require.NotEqual(t, scope, loginEmailScope(&account))

	config.Config.App.SessionSecret = ""
	require.Empty(t, loginEmailScope(&account))
}

func TestLoginEmailCodeIsScopedAndConsumed(t *testing.T) {
	_, _, cleanup := testhelper.SetupTestEnvironment(t)
	defer cleanup()
	ctx := context.Background()
	account := identity.User{ID: 224, Email: "codeduser@example.com", Password: "fixture-password-state"}
	otherAccount, changedEmail, changedPassword := account, account, account
	otherAccount.ID++
	changedEmail.Email = "updated@example.com"
	changedPassword.Password = "updated-fixture-password-state"
	const code = "123456"

	require.NoError(t, db.SetJSON(ctx, getEmailCodeKey("login", loginEmailScope(&account)), code, emailCodeExpiry))
	for _, candidate := range []identity.User{otherAccount, changedEmail, changedPassword} {
		require.EqualError(t, processLoginEmailVerification(ctx, code, &candidate), errEmailCodeInvalidOrExpired)
	}
	require.NoError(t, processLoginEmailVerification(ctx, code, &account))
	require.EqualError(t, processLoginEmailVerification(ctx, code, &account), errEmailCodeInvalidOrExpired)
}

func TestLoginEmailAttemptLimitSurvivesNewChallenge(t *testing.T) {
	_, redisServer, cleanup := testhelper.SetupTestEnvironment(t)
	defer cleanup()
	ctx := context.Background()
	account := identity.User{ID: 224, Email: "codeduser@example.com"}
	scope := loginEmailScope(&account)
	key := getEmailCodeKey("login", scope)
	require.NoError(t, db.SetJSON(ctx, key, "222222", emailCodeExpiry))
	require.NoError(t, db.SetJSON(ctx, getEmailCooldownKey("login", scope), "1", emailCodeCooldown))

	for range maxLoginEmailAttempts {
		require.EqualError(t, processLoginEmailVerification(ctx, "111111", &account), errEmailCodeInvalidOrExpired)
	}
	require.True(t, redisServer.Exists(db.PrefixedKey("email_code:login_attempts:{224}")))
	require.ErrorContains(t, processLoginEmailVerification(ctx, "", &account), errNeedEmailCodePrefix)

	redisServer.FastForward(emailCodeCooldown)
	// Store a replacement code as a resend would, without dispatching an email.
	require.NoError(t, db.SetJSON(ctx, key, "333333", emailCodeExpiry))
	require.EqualError(t, processLoginEmailVerification(ctx, "333333", &account), errLoginRateLimited)
	redisServer.FastForward(emailCodeExpiry - emailCodeCooldown)
	require.NoError(t, processLoginEmailVerification(ctx, "333333", &account))
}
