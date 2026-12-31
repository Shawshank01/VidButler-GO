package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/Shawshank01/VidButler-GO/internal/media"
)

const StoppedText = "Stopped."
const emptyAnswerRetryPrompt = "Please answer the user's request or call the appropriate tool. Do not leave the response empty."

type Call struct {
	ID, Name string
	Args     json.RawMessage
}
type Message struct {
	Role, Text, ID, Name string
	Calls                []Call
	Native               json.RawMessage
	Interaction          string
	Carried              bool
}
type Declaration struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Parameters  map[string]any `json:"parameters"`
}
type Provider interface {
	Chat(context.Context, []Message, []Declaration, func(string)) (Message, error)
}
type playlistDownload struct {
	kind    string
	choice  *media.ConfirmedPlaylist
	request media.DownloadOptions
}

func sameVariant(a, b media.DownloadOptions) bool {
	return a.AllowMKVFallback() == b.AllowMKVFallback() && first(a.Container, "mp4") == first(b.Container, "mp4") &&
		first(a.Format, "best") == first(b.Format, "best") &&
		a.Height == b.Height && a.ExactHeight == b.ExactHeight && a.MaxHeight == b.MaxHeight &&
		a.FormatCode == b.FormatCode && a.Compatible == b.Compatible
}

// A retry of either the original proposal or the final choice must respect the picker.
func (d playlistDownload) retry(o *media.DownloadOptions, index int) fields {
	if index != 0 {
		if !d.choice.All && !slices.Contains(d.choice.Items, index) {
			return fields{"skipped": true, "deselected": true, "confirmed_playlist": d.choice, "message": "The user excluded this entry. Do not retry or report it as downloaded."}
		}
	} else {
		items := slices.Clone(o.PlaylistItems)
		slices.Sort(items)
		original := slices.Equal(items, d.request.PlaylistItems) && o.Playlist == d.request.Playlist
		confirmed := d.choice.All && len(items) == 0 || len(items) > 0 && slices.Equal(items, d.choice.Items)
		if !original && !confirmed {
			return nil
		}
	}
	return fields{"skipped": true, "confirmed_playlist": d.choice, "message": "The confirmed playlist selection was already downloaded. Report the previous result. Do not retry."}
}

type Action struct {
	translationPreview func(context.Context) (fields, error)
	download           *media.DownloadOptions
	hasPicker          func(context.Context) (bool, error)
	URL                string
	Risky              bool
	Run                func(context.Context) (any, error)
	Immediate          any
}
type Tool struct {
	Declaration
	Prepare func(json.RawMessage) (Action, error)
}
type Approval struct {
	Name, URL string
	Args      json.RawMessage
	Foreign   bool
	Risky     bool
}
type Confirm func(context.Context, Approval) <-chan bool
type Agent struct {
	mu      sync.Mutex
	history []Message
}

type TurnResult struct {
	Text, StoppedBecause string
	Steps                int
}

func (a *Agent) Reset() { a.mu.Lock(); defer a.mu.Unlock(); a.history = nil }

func (a *Agent) HasHistory() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.history) > 0
}

// RestartSession keeps local history for follow-ups. Provider requests replay it as text.
func (a *Agent) RestartSession() {
	a.mu.Lock()
	defer a.mu.Unlock()
	for i := range a.history {
		a.history[i].Carried = true
		a.history[i].Interaction = ""
		a.history[i].Native = nil
	}
}

// A turn owns its provider requests and media calls through ctx.
func (a *Agent) Turn(ctx context.Context, p Provider, tools []Tool, prompt, mode string, confirm Confirm, delta func(string)) (outcome TurnResult, err error) {
	if !a.mu.TryLock() {
		return TurnResult{}, ErrBusy
	}
	defer a.mu.Unlock()
	if strings.TrimSpace(prompt) == "" {
		return TurnResult{}, &classifiedError{kind: "bad_request", message: "Message is empty."}
	}
	if utf8.RuneCountInString(prompt) > 4000 {
		return TurnResult{}, &classifiedError{kind: "bad_request", message: "Message is too long (max 4000 characters)."}
	}
	if mode != "always" && mode != "never" && mode != "risky" {
		return TurnResult{}, &SettingsError{Message: "Invalid confirmation mode."}
	}
	history := trimHistory(append([]Message(nil), a.history...))
	history = append(history, Message{Role: "user", Text: prompt})
	steps := 0
	defer func() {
		outcome.Steps = steps
		if err != nil {
			status := "The request failed before it finished."
			if errors.Is(ctx.Err(), context.Canceled) || errors.Is(err, context.Canceled) {
				status = StoppedText
			}
			history = finishInterruptedTurn(history, status)
		}
		a.history = history
	}()
	registry := map[string]Tool{}
	var declarations []Declaration
	for _, t := range tools {
		registry[t.Name] = t
		declarations = append(declarations, t.Declaration)
	}
	// A picker decision applies only to this turn, including later tool batches.
	var completedPlaylists []playlistDownload
	var playlistReceipts []string
	var retriedEmpty bool
	var retryHistory []Message
	var cookieGuidance string
	const maxSteps = 8
	for steps < maxSteps {
		if e := ctx.Err(); e != nil {
			return TurnResult{}, e
		}
		modelHistory := history
		if retryHistory != nil {
			modelHistory, retryHistory = retryHistory, nil
		}
		steps++
		reply, e := p.Chat(ctx, modelHistory, declarations, delta)
		if errors.Is(e, emptyReply) || e == nil && len(reply.Calls) == 0 && strings.TrimSpace(reply.Text) == "" {
			if !retriedEmpty && steps < maxSteps {
				retriedEmpty = true
				// Keep the retry prompt out of the conversation used to infer tool arguments.
				retryHistory = append(slices.Clone(history),
					Message{Role: "assistant", Native: reply.Native, Interaction: reply.Interaction},
					Message{Role: "user", Text: emptyAnswerRetryPrompt})
				continue
			}
			reply = Message{Text: "The model returned no response. Try again or select another model."}
			e = nil
		}
		if e != nil {
			return TurnResult{}, e
		}
		if len(reply.Calls) == 0 && ctx.Err() == nil && cookieGuidance != "" {
			reply.Text += "\n\n" + cookieGuidance
			event(ctx, fields{"type": "assistant_text", "text": reply.Text})
		}
		reply.Role = "assistant"
		record := reply
		record.Calls = slices.Clone(reply.Calls)
		history = append(history, record)
		if len(reply.Calls) > 0 && reply.Text != "" {
			event(ctx, map[string]any{"type": "assistant_text", "text": reply.Text})
		}
		if len(reply.Calls) == 0 {
			if e := ctx.Err(); e != nil {
				return TurnResult{}, e
			}
			return TurnResult{Text: reply.Text, StoppedBecause: "done"}, nil
		}
		cookieFailures, duplicates := 0, 0
		assistantIndex := len(history) - 1
		for i, call := range reply.Calls {
			if ctx.Err() != nil {
				return TurnResult{}, ctx.Err()
			}
			result := any(map[string]string{"error": "unknown tool"})
			var providerFailure error
			// Only successful playlist downloads, retries and verification reads
			// can establish or preserve a download-only completion.
			preserveReceipt := false
			if t, ok := registry[call.Name]; ok {
				args, inferredDelete := normalizeArgs(t, call.Args, history)
				history[assistantIndex].Calls[i].Args = args
				action, e := t.Prepare(args)
				reconfirm := false
				if e == nil && action.download != nil {
					for _, completed := range slices.Backward(completedPlaylists) {
						index, known := completed.choice.Match(action.URL)
						if !known {
							continue
						}
						if completed.kind != call.Name || !sameVariant(completed.request, *action.download) {
							if index != 0 && !completed.choice.All && !slices.Contains(completed.choice.Items, index) {
								reconfirm = true
							}
							continue
						}
						if skipped := completed.retry(action.download, index); skipped != nil {
							duplicates++
							preserveReceipt = true
							action.Immediate = skipped
							break
						}
					}
				}
				if e != nil {
					message := media.Diagnostic(e)
					if message == "" {
						message = "invalid arguments"
					}
					result = fields{"ok": false, "error": message}
				} else if action.Immediate != nil {
					result = action.Immediate
				} else {
					foreignURL := foreign(history, action.URL)
					cleanup := call.Name == "delete_files" && deletesConversionFiles(history, args)
					needsApproval := reconfirm || inferredDelete || cleanup || mode == "always" || (mode == "risky" && foreignURL)
					if !needsApproval && mode == "risky" && action.Risky {
						// Only inspect user-provided playlists before approval. A failed
						// inspection follows the usual tool error path without downloading.
						picker := false
						if action.hasPicker != nil {
							picker, e = action.hasPicker(ctx)
						}
						needsApproval = !picker && e == nil
					}
					ask := func(details json.RawMessage) bool {
						if confirm == nil {
							return false
						}
						wait, cancel := context.WithTimeout(ctx, 5*time.Minute)
						defer cancel()
						select {
						case approved := <-confirm(wait, Approval{call.Name, action.URL, details, foreignURL, action.Risky}):
							return approved && wait.Err() == nil
						case <-wait.Done():
							return false
						}
					}
					allowed := !needsApproval || ask(args)
					if allowed && action.translationPreview != nil {
						var preview fields
						preview, e = action.translationPreview(ctx)
						if e == nil {
							if client, ok := p.(*Client); ok {
								preview["provider"] = client.id + " / " + client.model
							}
							var details json.RawMessage
							details, e = json.Marshal(preview)
							if e == nil {
								allowed = ask(details)
							}
						}
					}
					if e := ctx.Err(); e != nil {
						return TurnResult{}, e
					}
					if allowed {
						event(ctx, map[string]any{"type": "tool_start", "id": call.ID, "name": call.Name, "args": args, "description": call.Name})
						if e == nil {
							result, e = action.Run(ctx)
						}
						if errors.Is(e, media.ErrPlaylistCancelled) {
							event(ctx, fields{"type": "tool_result", "id": call.ID, "name": call.Name, "ok": false, "cancelled": true, "result": fields{}})
							return TurnResult{}, context.Canceled
						}
						var payload fields
						if e == nil {
							if download, ok := result.(media.DownloadResult); ok && download.ConfirmedPlaylist != nil {
								if action.download != nil && (len(download.Files) > 0 || len(download.Existing) > 0) {
									request := *action.download
									request.PlaylistItems = slices.Clone(request.PlaylistItems)
									slices.Sort(request.PlaylistItems)
									completedPlaylists = append(completedPlaylists, playlistDownload{kind: call.Name, choice: download.ConfirmedPlaylist, request: request})
								}
								if len(download.Files) > 0 {
									playlistReceipts = append(playlistReceipts, playlistReceipt(download))
									preserveReceipt = true
								}
							} else if call.Name == "list_downloads" || call.Name == "get_online_video_info" {
								preserveReceipt = true
							}
							result, payload = splitToolResult(call.Name, result)
						} else {
							detail := media.Diagnostic(e)
							var providerHTTP *ProviderHTTPError
							if ctx.Err() == nil {
								if errors.As(e, &providerHTTP) {
									detail = "Could not summarize the complete caption track."
									if action.translationPreview != nil {
										detail = "Could not translate the complete caption track."
									}
									providerFailure = e
								} else if summary, guidance := macCookieGuidance(e); guidance != "" {
									detail, cookieGuidance = summary, guidance
									cookieFailures++
								}
							}
							payload = fields{"error": first(detail, "media operation failed")}
							if errors.Is(e, media.ErrSubtitleUnavailable) {
								payload["errorKind"] = "subtitle_unavailable"
							}
							failure := maps.Clone(payload)
							failure["ok"] = false
							result = failure
						}
						event(ctx, map[string]any{"type": "tool_result", "id": call.ID, "name": call.Name, "ok": e == nil, "cancelled": ctx.Err() != nil, "result": payload})
					} else {
						event(ctx, map[string]any{"type": "tool_denied", "id": call.ID, "name": call.Name, "description": call.Name, "args": args})
						result = map[string]string{"error": "permission denied"}
					}
				}
			}
			if !preserveReceipt {
				playlistReceipts = nil
			}
			data, e := json.Marshal(result)
			if e != nil {
				return TurnResult{}, e
			}
			limit := 30000
			if call.Name == "get_video_transcript" {
				limit = 2*60000 + 1024
			}
			data = shapeResult(data, limit)
			history = append(history, Message{Role: "tool", ID: call.ID, Name: call.Name, Text: string(data)})
			if providerFailure != nil {
				return TurnResult{}, providerFailure
			}
		}
		// Keep a tool response for every call before closing a retry loop.
		if duplicates == len(reply.Calls) && len(playlistReceipts) > 0 {
			break
		}
		if ctx.Err() == nil && cookieFailures == len(reply.Calls) {
			history = append(history, Message{Role: "assistant", Text: cookieGuidance})
			event(ctx, fields{"type": "assistant_text", "text": cookieGuidance})
			return TurnResult{Text: cookieGuidance, StoppedBecause: "done"}, nil
		}
	}
	if err := ctx.Err(); err != nil {
		return TurnResult{}, err
	}
	text := fmt.Sprintf("I stopped after %d steps without finishing. Tell me if you want me to continue.", maxSteps)
	reason := "max_steps"
	if len(playlistReceipts) > 0 {
		text = strings.Join(playlistReceipts, "\n")
		reason = "done"
	}
	if cookieGuidance != "" {
		text += "\n\n" + cookieGuidance
	}
	history = append(history, Message{Role: "assistant", Text: text})
	event(ctx, fields{"type": "assistant_text", "text": text})
	return TurnResult{Text: text, StoppedBecause: reason}, nil
}

func trimHistory(history []Message) []Message {
	for len(history) > 40 {
		start := 1
		for start < len(history) && history[start].Role != "user" {
			start++
		}
		if start == len(history) {
			break
		}
		history = history[start:]
	}
	return history
}

func finishInterruptedTurn(history []Message, status string) []Message {
	for i := len(history) - 1; i >= 0; i-- {
		if history[i].Role == "user" {
			break
		}
		if history[i].Role != "assistant" {
			continue
		}
		for _, call := range history[i].Calls {
			answered := false
			for _, result := range history[i+1:] {
				answered = answered || result.Role == "tool" && result.ID == call.ID
			}
			if !answered {
				history = append(history, Message{Role: "tool", ID: call.ID, Name: call.Name, Text: `{"error":"tool was stopped before it finished"}`})
			}
		}
		break
	}
	if len(history) == 0 || history[len(history)-1].Role == "assistant" {
		return history
	}
	return append(history, Message{Role: "assistant", Text: status})
}
