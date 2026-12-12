// SPDX-License-Identifier: Apache-2.0
// Copyright Tony Burns

// Command tbhbdev-workflows is the worker main. For the skeleton it registers the issue and build
// workflows and every stub activity on each queue's worker.
package main

import (
	"flag"
	"log"
	"os"
	"os/signal"

	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/worker"

	bactivities "github.com/tbhb-dev/pr-workflow-spike/factory/workflows/build/activities"
	bworkflow "github.com/tbhb-dev/pr-workflow-spike/factory/workflows/build/workflow"
	"github.com/tbhb-dev/pr-workflow-spike/factory/workflows/internal/queues"
	iactivities "github.com/tbhb-dev/pr-workflow-spike/factory/workflows/issue/activities"
	iworkflow "github.com/tbhb-dev/pr-workflow-spike/factory/workflows/issue/workflow"
)

func main() {
	addr := flag.String("addr", "localhost:7233", "Temporal frontend")
	ns := flag.String("namespace", "default", "Temporal namespace; one ending in -live is live mode, any other is skeleton")
	flag.Parse()
	c, err := client.Dial(client.Options{HostPort: *addr, Namespace: *ns})
	if err != nil {
		log.Fatal(err)
	}
	defer c.Close()
	ia, ba := iactivities.New(), bactivities.New()
	var ws []worker.Worker
	for _, q := range []string{queues.Workflows, queues.WorkflowsAPI, queues.WorkflowsGitHub, queues.WorkflowsRuns,
		queues.WorkflowsChecks, queues.WorkflowsPolicy, queues.WorkflowsStart, queues.WorkflowsEvents} {
		w := worker.New(c, q, worker.Options{})
		iworkflow.Register(w, ia)
		bworkflow.Register(w, ba)
		if err := w.Start(); err != nil {
			log.Fatal(err)
		}
		ws = append(ws, w)
	}
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt)
	<-stop
	for _, w := range ws {
		w.Stop()
	}
}
