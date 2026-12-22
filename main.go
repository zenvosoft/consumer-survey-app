// Command consumer-survey-app collects product feedback from consumers: by an
// interviewer in a shop or at an event, or on a public page without sign-in.
package main

import (
	"log"

	"zenvosoft.com/consumer-survey-app/internal/domain"
	"zenvosoft.com/consumer-survey-app/internal/handlers"
	"zenvosoft.com/consumer-survey-app/internal/platform/auth"
	"zenvosoft.com/consumer-survey-app/internal/platform/web"
	"zenvosoft.com/consumer-survey-app/ui"
)

func main() {
	app, err := web.New(web.Config{
		Name:    "Consumer Survey App",
		Tagline: "Product feedback from the shop floor to the result",
		Accent:  "#4f46e5",
		Port:    8140,
		RoleNames: map[string]string{
			auth.Viewer:     "Viewer",
			auth.Operator:   "Interviewer",
			auth.Supervisor: "Researcher",
		},
		Nav: []web.NavItem{
			{Label: "Dashboard", Path: "/dashboard", Role: auth.Viewer},
			{Label: "Surveys", Path: "/surveys", Role: auth.Viewer},
			{Label: "My interviews", Path: "/interviews", Role: auth.Operator},
			{Label: "Interviewers", Path: "/interviewers", Role: auth.Supervisor},
			{Label: "Contacts", Path: "/contacts", Role: auth.Supervisor},
		},
		Templates: ui.Templates,
		Static:    ui.Static,
	})
	if err != nil {
		log.Fatal(err)
	}
	svc := domain.New(app.DB, app.Audit)
	app.OnStart(svc.KeepErasing(app.Log))
	handlers.Register(app, svc)
	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}
