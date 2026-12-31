package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/kdsmith18542/rnd/internal/agent"
	"github.com/kdsmith18542/rnd/internal/model"
	"github.com/kdsmith18542/rnd/internal/research"
)

func newRunCmd() *cobra.Command {
	var projectRef, modelRef, sessionID string
	cmd := &cobra.Command{
		Use:   "run [prompt...]",
		Short: "Ask the built-in R&D analyst from the terminal (writes documents, never code)",
		Long: `Run one prompt against the built-in R&D analyst from the terminal.

The analyst searches Semantic Scholar / OpenAlex / arXiv, reads papers, maintains
the project's research library and notes, and writes plans, engineering docs,
literature reviews and research papers into the project's Documents. It never
edits code or runs shell commands. Output is streamed to stdout; progress and
the session id go to stderr.

Use "-" or no arguments to read the prompt from stdin.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			rt, err := BuildRuntime()
			if err != nil {
				return err
			}
			defer rt.Close()

			pr, err := resolveProject(rt, projectRef)
			if err != nil {
				return err
			}
			prompt := strings.TrimSpace(strings.Join(args, " "))
			if prompt == "" || prompt == "-" {
				raw, rerr := io.ReadAll(os.Stdin)
				if rerr != nil {
					return rerr
				}
				prompt = strings.TrimSpace(string(raw))
			}
			if prompt == "" {
				return errors.New("prompt is required (pass it as arguments or on stdin)")
			}

			modelChoice := strings.TrimSpace(modelRef)
			var sess *model.Session
			if sessionID != "" {
				sess, err = rt.Store.GetSession(sessionID)
				if err != nil {
					return fmt.Errorf("session not found: %s", sessionID)
				}
				if modelChoice != "" && modelChoice != sess.Model {
					if _, _, rerr := rt.Registry.ResolveConfigured(modelChoice); rerr != nil {
						return rerr
					}
					sess.Model = modelChoice
					if uerr := rt.Store.UpdateSession(sess); uerr != nil {
						return uerr
					}
				}
				if strings.TrimSpace(sess.Model) == "" {
					return errors.New("session has no model; pass --model provider/model")
				}
			} else {
				if modelChoice == "" {
					modelChoice = pr.DefaultModel
				}
				if modelChoice == "" {
					modelChoice = rt.Cfg.Get().DefaultModel
				}
				if modelChoice == "" {
					return errors.New("no model selected: pass --model provider/model (e.g. opencode-go/<model>, openrouter/<vendor>/<model>, mimo/mimo-v2.6-pro, or mock/analyst for the offline demo)")
				}
				if _, _, rerr := rt.Registry.ResolveConfigured(modelChoice); rerr != nil {
					return rerr
				}
				sess = &model.Session{ProjectID: pr.ID, Title: "New research session", Model: modelChoice}
				if cerr := rt.Store.CreateSession(sess); cerr != nil {
					return cerr
				}
			}

			runner := agent.NewRunner(rt.Store, rt.Research, rt.Registry, rt.Cfg, rt.Hub)
			eventsCh, unsub := rt.Hub.Subscribe()
			defer unsub()

			out := cmd.OutOrStdout()
			errOut := cmd.ErrOrStderr()
			toolCalls := 0
			totalTokens := 0
			totalCost := 0.0
			printedText := false
			hadTool := false

			done := make(chan struct{})
			go func() {
				defer close(done)
				for ev := range eventsCh {
					switch ev.Type {
					case "text.delta":
						if d, ok := ev.Data["delta"].(string); ok {
							fmt.Fprint(out, d)
							printedText = true
						}
					case "tool.started":
						toolCalls++
						hadTool = true
						if printedText {
							fmt.Fprintln(out)
							printedText = false
						}
						summary, _ := ev.Data["summary"].(string)
						if summary == "" {
							summary = fmt.Sprint(ev.Data["name"])
						}
						fmt.Fprintf(errOut, "[tool] %s\n", summary)
					case "tool.finished":
						if okv, _ := ev.Data["ok"].(bool); !okv {
							fmt.Fprintf(errOut, "[tool] failed: %s\n", research.TruncateText(fmt.Sprint(ev.Data["output"]), 400))
						}
					case "document.updated":
						if doc, ok := ev.Data["document"].(map[string]any); ok {
							fmt.Fprintf(errOut, "[document] %v → %v (saved to Documents; export from the GUI)\n", doc["title"], doc["filename"])
						}
					case "session.status":
						st, _ := ev.Data["status"].(string)
						if st == "error" {
							if printedText {
								fmt.Fprintln(out)
								printedText = false
							}
							fmt.Fprintf(errOut, "\n[error] %v\n", ev.Data["error"])
						}
						if st == "idle" {
							if intr, _ := ev.Data["interrupted"].(bool); intr {
								if printedText {
									fmt.Fprintln(out)
									printedText = false
								}
								fmt.Fprintln(errOut, "\n[interrupted]")
							}
						}
					case "usage":
						if u, ok := ev.Data["usage"].(model.Usage); ok {
							totalTokens += u.TotalTokens
							totalCost += u.Cost
						}
					}
				}
			}()

			ctx, stop := signalContext()
			defer stop()
			runErr := runner.Run(ctx, sess.ID, prompt)
			unsub() // closes the channel after any buffered events are still delivered
			<-done

			if printedText {
				fmt.Fprintln(out)
			}
			if hadTool && !printedText {
				// keep output tidy when the last thing printed was a tool line
			}
			fmt.Fprintf(errOut, "session: %s  model: %s  tools: %d", sess.ID, sess.Model, toolCalls)
			if totalTokens > 0 {
				fmt.Fprintf(errOut, "  tokens: %d", totalTokens)
			}
			if totalCost > 0 {
				fmt.Fprintf(errOut, "  cost: $%.4f", totalCost)
			}
			fmt.Fprintln(errOut)
			return runErr
		},
	}
	cmd.Flags().StringVarP(&projectRef, "project", "p", "", "Project ID or path (default: RND_PROJECT, configured default, or current directory)")
	cmd.Flags().StringVarP(&modelRef, "model", "m", "", "Model reference: provider/model (e.g. opencode-go/<id>, openrouter/<vendor>/<id>, mimo/mimo-v2.6-pro, mock/analyst)")
	cmd.Flags().StringVar(&sessionID, "session", "", "Continue an existing session by ID (new session if omitted)")
	return cmd
}
