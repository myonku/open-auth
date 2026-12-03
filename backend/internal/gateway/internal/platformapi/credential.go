package platformapi

import (
	"context"
	"net/http"

	"open-auth/internal/authenticator/credential"
	"open-auth/internal/authenticator/operation"
	"open-auth/internal/authenticator/session"
)

func (g routes) registerCredentials(register registerRoute) {
	p := g.platform
	register("POST "+api+"/credentials/login-alias", writePlatform(g, p.ChangeAlias))
	register("POST "+api+"/credentials/password", writePlatform(g, p.Credentials.ChangePassword))
	register("POST "+api+"/credentials/email-verifications", writePlatform(g, p.Credentials.StartEmail))
	register("POST "+api+"/credentials/email-binding", writePlatform(g, p.Credentials.SetEmail))
	register("GET "+api+"/registration/organizations", func(w http.ResponseWriter, r *http.Request) {
		out, err := p.OpenRegistration(r.Context())
		reply(w, out, err, http.StatusOK)
	})
	register("POST "+api+"/registration/email-verifications", publicWrite(g, func(ctx context.Context, key string, in struct {
		Email string `json:"email"`
	}) (operation.Result, error) {
		return p.Credentials.StartEmail(ctx, session.Actor{}, key, credential.EmailRequest{Email: in.Email})
	}, http.StatusAccepted))
	register("POST "+api+"/registration/requests/status", publicWrite(g, func(ctx context.Context, _ string, in struct {
		Code string `json:"verification_code"`
	}) (operation.Result, error) {
		return p.RegistrationResult(ctx, in.Code)
	}, http.StatusOK))
	register("POST "+api+"/registration/requests/withdraw", publicWrite(g, func(ctx context.Context, key string, in struct {
		Code string `json:"verification_code"`
	}) (operation.Result, error) {
		return p.WithdrawRegistration(ctx, in.Code, key)
	}, http.StatusOK))
	register("POST "+api+"/registration/requests", publicWrite(g, p.Register, http.StatusAccepted))
	register("POST "+api+"/credentials/recovery", publicWrite(g, func(ctx context.Context, key string, in struct {
		Email string `json:"email"`
	}) (map[string]string, error) {
		err := p.Credentials.RecoverByEmail(ctx, in.Email, key)
		return map[string]string{"state": "accepted"}, err
	}, http.StatusAccepted))
	register("POST "+api+"/credentials/email-actions/redeem", publicWrite(g, func(ctx context.Context, key string, in struct {
		Code string `json:"action_code"`
	}) (operation.Result, error) {
		return p.Credentials.RedeemEmailChange(ctx, in.Code, key)
	}, http.StatusOK))
	register("POST "+api+"/credentials/actions/redeem", publicWrite(g, func(ctx context.Context, key string, in struct {
		Code     string `json:"action_code"`
		Password string `json:"new_password"`
	}) (operation.Result, error) {
		return p.Credentials.Redeem(ctx, in.Code, in.Password, key)
	}, http.StatusOK))
}
