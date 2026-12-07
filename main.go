package main

import (
	"embed"
	"log"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/fqix/lima-desktop/internal/service"
)

// Wails uses Go's `embed` package to embed the frontend files into the binary.
// Any files in the frontend/dist folder will be embedded into the binary and
// made available to the frontend.
// See https://pkg.go.dev/embed for more information.

//go:embed all:frontend/dist
var assets embed.FS

// build/config.yml holds the version of the app; the release workflow writes the version of the
// tag into it before building. Embedding it tells the running app which version it is.
//
//go:embed build/config.yml
var buildConfig string

// main function serves as the application's entry point. It initializes the application, creates a window,
// then runs the application and logs any error that might occur.
func main() {

	// Create a new Wails application by providing the necessary options.
	// Variables 'Name' and 'Description' are for application metadata.
	// 'Assets' configures the asset server with the 'FS' variable pointing to the frontend files.
	// 'Services' is a list of Go struct instances. The frontend has access to the methods of these instances.
	// 'Mac' options tailor the application when running an macOS.
	instances := service.NewInstanceService()
	clusters := service.NewClusterService(instances)
	app := application.New(application.Options{
		Name:        "Lima Desktop",
		Description: "Desktop client for Lima virtual machines",
		// The order matters: the cluster service drives limactl through the instance service, which
		// therefore has to start first; the settings service reads the settings that the instance
		// service loads.
		Services: []application.Service{
			application.NewService(instances),
			application.NewService(clusters),
			application.NewService(service.NewSettingsService(instances, clusters, service.AppVersion(buildConfig))),
		},
		Assets: application.AssetOptions{
			Handler: application.AssetFileServerFS(assets),
		},
		Mac: application.MacOptions{
			ApplicationShouldTerminateAfterLastWindowClosed: true,
		},
	})

	// Create a new window with the necessary options.
	// 'Title' is the title of the window.
	// 'Mac' options tailor the window when running on macOS.
	// 'BackgroundColour' is the background colour of the window.
	// 'URL' is the URL that will be loaded into the webview.
	app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title:     "Lima Desktop",
		Width:     1100,
		Height:    680,
		MinWidth:  900,
		MinHeight: 520,
		Mac: application.MacWindow{
			InvisibleTitleBarHeight: 50,
			Backdrop:                application.MacBackdropTranslucent,
			TitleBar:                application.MacTitleBarHiddenInset,
		},
		BackgroundColour: application.NewRGB(22, 24, 29),
		URL:              "/",
	})

	// Run the application. This blocks until the application has been exited.
	err := app.Run()

	// If an error occurred while running the application, log it and exit.
	if err != nil {
		log.Fatal(err)
	}
}
