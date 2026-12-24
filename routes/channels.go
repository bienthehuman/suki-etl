package routes

import (
	"go.laravel.com/routing"
	"go.laravel.com/web"

	"app/models"
)

func Channels(channel *routing.Channels) {
	// Every signed-in user may see the dashboard...
	channel.Private("dashboard", func(_ *web.Request, _ *models.User) (bool, error) {
		return true, nil
	})
}
