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
		input, err := decodeBody[struct {
			Name string `json:"name"`
		}](r)
		if err != nil {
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
	r.Delete("/me/sessions/{id}", idEndpoint(func(r *http.Request, id uint) (any, error) {
		return nil, a.accounts.RevokeSession(r.Context(), UserFromContext(r.Context()), id)
	}))
	r.Post("/me/disable", a.disableSelf)
	r.Post("/account/recovery", a.recoverAccount)
}

func (a *apiHandler) withAccountAttempt(w http.ResponseWriter, r *http.Request, fn func() error) {
	if !a.accountAttempt(w, r) {
		return
	}
	defer func() { <-a.pages.authWork }()
	if err := fn(); err != nil {
		apiError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *apiHandler) changePassword(w http.ResponseWriter, r *http.Request) {
	a.withAccountAttempt(w, r, func() error {
		input, err := decodeBody[struct {
			CurrentPassword string `json:"current_password"`
			Password        string `json:"password"`
		}](r)
		if err != nil {
			return err
		}
		token, err := a.accounts.ChangePassword(r.Context(), UserFromContext(r.Context()), sessionToken(r), input.CurrentPassword, input.Password)
		if err != nil {
			return err
		}
		a.pages.setSessionCookie(w, token)
		return nil
	})
}

func (a *apiHandler) disableSelf(w http.ResponseWriter, r *http.Request) {
	a.withAccountAttempt(w, r, func() error {
		actor, err := a.accounts.User(r.Context(), UserFromContext(r.Context()))
		if err != nil {
			return err
		}
		input, err := decodeBody[struct {
			Password string `json:"password"`
		}](r)
		if err != nil {
			return err
		}
		if err := a.accounts.SetDisabled(r.Context(), actor, actor.ID, true, input.Password); err != nil {
			return err
		}
		http.SetCookie(w, &http.Cookie{Name: "session_token", Path: "/", MaxAge: -1, HttpOnly: true, Secure: a.pages.SecureCookies, SameSite: http.SameSiteLaxMode})
		return nil
	})
}

func (a *apiHandler) recoverAccount(w http.ResponseWriter, r *http.Request) {
	a.withAccountAttempt(w, r, func() error {
		input, err := decodeBody[struct {
			Token    string `json:"token"`
			Password string `json:"password"`
		}](r)
		if err != nil {
			return err
		}
		return a.accounts.Recover(r.Context(), input.Token, input.Password)
	})
}
