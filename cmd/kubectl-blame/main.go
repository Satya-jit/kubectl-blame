// kubectl-blame answers "who changed this resource last, when, and
// was it GitOps or by hand?" Installed as a kubectl plugin it runs as:
//
//	kubectl blame deploy/checkout [-n namespace]
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"

	"github.com/Satya-jit/kubectl-blame/internal/blame"
	"github.com/Satya-jit/kubectl-blame/internal/kube"
	"github.com/Satya-jit/kubectl-blame/internal/report"
)

var version = "dev"

const usage = `kubectl-blame — who changed this resource last?

Usage:
  kubectl blame <kind>/<name> [-n namespace] [flags]
  kubectl blame <kind> <name> [-n namespace] [flags]

Kind accepts deploy, deployments, Deployment, deployments.apps, and
the usual kubectl short names (po, svc, cm, ing, sts, ds, ...).

Flags:
  -n, --namespace string   namespace (default: from kubeconfig context)
      --context string     kubeconfig context to use
      --kubeconfig string  path to kubeconfig file
  -o, --output string      output format: text or json (default "text")
      --version            print version and exit

Exit code is 0 whenever a report is produced. It is 1 only on error
(resource not found, no cluster access, bad flags).
`

func main() { os.Exit(run(os.Args[1:])) }

func run(args []string) int {
	// Help is a success, on stdout, wherever it appears before "--".
	for _, a := range args {
		if a == "--" {
			break
		}
		if a == "-h" || a == "--help" || a == "-help" {
			fmt.Fprint(os.Stdout, usage)
			return 0
		}
	}
	// Flags may come before or after the resource, so pull
	// positionals out first with a tolerant scan, then let flag
	// parse the rest.
	positionals, flagArgs := splitArgs(args)

	fs := flag.NewFlagSet("kubectl-blame", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	fs.Usage = func() { fmt.Fprint(os.Stderr, usage) }
	var namespace, kubeContext, kubeconfig, output string
	var showVersion bool
	fs.StringVar(&namespace, "n", "", "")
	fs.StringVar(&namespace, "namespace", "", "")
	fs.StringVar(&kubeContext, "context", "", "")
	fs.StringVar(&kubeconfig, "kubeconfig", "", "")
	fs.StringVar(&output, "o", "text", "")
	fs.StringVar(&output, "output", "text", "")
	fs.BoolVar(&showVersion, "version", false, "")
	if err := fs.Parse(flagArgs); err != nil {
		return 1
	}
	if showVersion {
		fmt.Println("kubectl-blame", version)
		return 0
	}
	output = strings.ToLower(output)
	if output != "text" && output != "json" {
		fmt.Fprintf(os.Stderr, "unknown output format %q (want text or json)\n", output)
		return 1
	}

	kind, name, err := resourceRef(positionals)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		fmt.Fprint(os.Stderr, usage)
		return 1
	}

	client, err := kube.New(kube.Options{
		Kubeconfig: kubeconfig,
		Context:    kubeContext,
		Namespace:  namespace,
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		return 1
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	res, err := client.Get(ctx, kind, name)
	if err != nil {
		if apierrors.IsNotFound(err) {
			fmt.Fprintf(os.Stderr, "%s %q not found in namespace %q\n", kind, name, client.Namespace)
		} else {
			fmt.Fprintln(os.Stderr, "error:", err)
		}
		return 1
	}

	result := report.Result{
		Kind:            res.Kind,
		Name:            res.Name,
		Namespace:       res.Namespace,
		Generation:      res.Generation,
		ResourceVersion: res.ResourceVersion,
		CreatedAt:       res.CreatedAt,
		Report:          blame.Analyze(res, time.Now()),
	}
	if output == "json" {
		err = report.JSON(os.Stdout, result)
	} else {
		err = report.Text(os.Stdout, result)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		return 1
	}
	return 0
}

// resourceRef accepts ["deploy/checkout"] or ["deploy", "checkout"].
func resourceRef(positionals []string) (kind, name string, err error) {
	switch len(positionals) {
	case 1:
		k, n, ok := strings.Cut(positionals[0], "/")
		if !ok || k == "" || n == "" {
			return "", "", fmt.Errorf("expected <kind>/<name>, got %q", positionals[0])
		}
		return k, n, nil
	case 2:
		return positionals[0], positionals[1], nil
	default:
		return "", "", fmt.Errorf("expected a resource, e.g. deploy/checkout")
	}
}

var valueFlags = map[string]bool{
	"-n": true, "--namespace": true, "-namespace": true,
	"--context": true, "-context": true,
	"--kubeconfig": true, "-kubeconfig": true,
	"-o": true, "--output": true, "-output": true,
}

// splitArgs separates positionals from flags so both
// "kubectl blame deploy/x -n prod" and "kubectl blame -n prod deploy/x"
// work.
func splitArgs(args []string) (positionals, flags []string) {
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			// Everything after "--" is positional, even if it
			// looks like a flag.
			positionals = append(positionals, args[i+1:]...)
			break
		}
		if !strings.HasPrefix(a, "-") || a == "-" {
			positionals = append(positionals, a)
			continue
		}
		// Joined short flags kubectl users type: -nprod, -ojson.
		if len(a) > 2 && a[1] != '-' && valueFlags[a[:2]] && !strings.Contains(a, "=") {
			flags = append(flags, a[:2], a[2:])
			continue
		}
		flags = append(flags, a)
		name := a
		if eq := strings.Index(a, "="); eq >= 0 {
			name = a[:eq]
		} else if valueFlags[name] && i+1 < len(args) {
			i++
			flags = append(flags, args[i])
		}
	}
	return positionals, flags
}
