// Command label-compliance-checker compares label text with approved wording.
package main

import (
	"log"

	"zenvosoft.com/label-compliance-checker/internal/domain"
	"zenvosoft.com/label-compliance-checker/internal/handlers"
	"zenvosoft.com/label-compliance-checker/internal/platform/auth"
	"zenvosoft.com/label-compliance-checker/internal/platform/web"
	"zenvosoft.com/label-compliance-checker/ui"
)

func main() {
	app, err := web.New(web.Config{
		Name:    "Label Compliance Checker",
		Tagline: "Label text against approved wording",
		Accent:  "#1d4ed8",
		Port:    8092,
		RoleNames: map[string]string{
			auth.Viewer:     "Viewer",
			auth.Operator:   "Artwork and labelling",
			auth.Supervisor: "Regulatory affairs",
		},
		Nav: []web.NavItem{
			{Label: "Dashboard", Path: "/dashboard", Role: auth.Viewer},
			{Label: "Artworks", Path: "/artworks", Role: auth.Viewer},
			{Label: "Quick comparison", Path: "/try", Role: auth.Viewer},
			{Label: "Specifications", Path: "/specs", Role: auth.Viewer},
			{Label: "Approved wording", Path: "/statements", Role: auth.Viewer},
			{Label: "Forbidden phrases", Path: "/phrases", Role: auth.Viewer},
			{Label: "Markets", Path: "/markets", Role: auth.Viewer},
			{Label: "Reports", Path: "/reports", Role: auth.Viewer},
			{Label: "Rules", Path: "/settings", Role: auth.Supervisor},
		},
		Templates: ui.Templates,
		Static:    ui.Static,
	})
	if err != nil {
		log.Fatal(err)
	}
	svc := domain.New(app.DB, app.Audit)
	handlers.Register(app, svc)
	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}
