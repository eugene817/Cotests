package server

import (
	"net/http"

	"cotests/internal/account"
	"github.com/go-chi/chi/v5"
)

func (a *apiHandler) accountRoutes(r chi.Router) {
	r.Get("/me", endpoint(func(w http.ResponseWriter, r *http.Request) (any, error) {
		user, err := a.accounts.User(r.Context(), UserFromContext(r.Context()))
		if err != nil {
			return nil, err
		}
		return account.Present(user), nil
	}))
	r.Put("/me", endpoint(func(w http.ResponseWriter, r *http.Request) (any, error) {
		var input struct {
			Name string `json:"name"`
		}
		if err := decodeJSON(r, &input); err != nil {
			return nil, err
		}
		user, err := a.accounts.UpdateProfile(r.Context(), UserFromContext(r.Context()), input.Name)
		if err != nil {
			return nil, err
		}
		return account.Present(user), nil
	}))
	r.Post("/me/password", a.changePassword)
	r.Get("/me/sessions", endpoint(func(w http.ResponseWriter, r *http.Request) (any, error) {
		limit, offset, err := pageBounds(r)
		if err != nil {
			return nil, err
		}
		return a.accounts.Sessions(r.Context(), UserFromContext(r.Context()), sessionToken(r), limit, offset)
	}))
	r.Delete("/me/sessions/{id}", endpoint(func(w http.ResponseWriter, r *http.Request) (any, error) {
		id, err := routeID(r, "id")
		if err != nil {
			return nil, err
		}
		return nil, a.accounts.RevokeSession(r.Context(), UserFromContext(r.Context()), id)
	}))
	r.Post("/me/disable", a.disableSelf)
	r.Post("/account/recovery", a.recoverAccount)
}

func (a *apiHandler) changePassword(w http.ResponseWriter, r *http.Request) {
	if !a.accountAttempt(w, r) {
		return
	}
	defer func() { <-a.pages.authWork }()
	var input struct {
		CurrentPassword string `json:"current_password"`
		Password        string `json:"password"`
	}
	if err := decodeJSON(r, &input); err != nil {
		apiError(w, err)
		return
	}
	token, err := a.accounts.ChangePassword(r.Context(), UserFromContext(r.Context()), sessionToken(r), input.CurrentPassword, input.Password)
	if err != nil {
		apiError(w, err)
		return
	}
	a.pages.setSessionCookie(w, token)
	w.WriteHeader(http.StatusNoContent)
}

func (a *apiHandler) disableSelf(w http.ResponseWriter, r *http.Request) {
	if !a.accountAttempt(w, r) {
		return
	}
	defer func() { <-a.pages.authWork }()
	actor, err := a.accounts.User(r.Context(), UserFromContext(r.Context()))
	if err != nil {
		apiError(w, err)
		return
	}
	var input struct {
		Password string `json:"password"`
	}
	if err := decodeJSON(r, &input); err != nil {
		apiError(w, err)
		return
	}
	if err := a.accounts.SetDisabled(r.Context(), actor, actor.ID, true, input.Password); err != nil {
		apiError(w, err)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: "session_token", Path: "/", MaxAge: -1, HttpOnly: true, Secure: a.pages.SecureCookies, SameSite: http.SameSiteLaxMode})
	w.WriteHeader(http.StatusNoContent)
}

func (a *apiHandler) recoverAccount(w http.ResponseWriter, r *http.Request) {
	if !a.accountAttempt(w, r) {
		return
	}
	defer func() { <-a.pages.authWork }()
	var input struct {
		Token    string `json:"token"`
		Password string `json:"password"`
	}
	if err := decodeJSON(r, &input); err != nil {
		apiError(w, err)
		return
	}
	if err := a.accounts.Recover(r.Context(), input.Token, input.Password); err != nil {
		apiError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
