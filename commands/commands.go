package commands

import laravel "go.laravel.com"

var All = []laravel.Command{
	&CreateLedger{},
	&Inspire{},
	&LoadLedger{},
	&MeasurePipeline{},
	&ReconcilePipeline{},
	&RunPipeline{},
}
