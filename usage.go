package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

const rubricExample = `"rubric":{"safety":80,"speed":20}`

const inputUsage = "Reads one JSON object from FILE or standard input."

// One text per command that works on a run. The other commands share help.
var commandUsage = map[string]string{
	"parse": `parse --host codex|claude|antigravity --shortcut MESSAGE
Pass the whole latest message. Reads no files and sends nothing.`,
	"propose": `propose --host codex|claude|antigravity --shortcut MESSAGE
Suggests a command for a clear request that parse refuses. The user still has to
confirm it. Reads no files and sends nothing.`,
	"prepare": `prepare --host codex|claude|antigravity --shortcut SHORTCUT [--summary] [--desktop] [--input-file FILE]
` + inputUsage + ` Saves a run and sends nothing.
  Plan     {"brief":"..."}
  Prose    {"brief":"...","artifact":"text to review"}
  Code     {"brief":"...","files":["src/a.go"],"source_dirs":["src"],"base":"main"}
  Checks   "checks":[{"name":"unit","result":"pass","covers":"pause and resume"}]
  Table    ` + rubricExample + `   Positive weights totaling 100
  Auto     "auto_choices":{"claude":{"family":"fable","evidence":"..."}}
Use the returned run ID with the other commands.`,
	"material": "material --run ID\nShows the frozen material that reviewers get. Sends nothing.",
	"status":   "status --run ID\nShows who has answered, also while reviewers are still answering. Sends nothing.",
	"metrics":  "metrics --run ID\nShows time, size and usage per call after first. Sends nothing.",
	"finish":   "finish --run ID\nDeletes the material, drafts and answers of a run. Save the results first.",
	"prefetch": `prefetch --run ID [--desktop]
Sends the first round, which may be billed. Answers stay hidden until first.`,
	"first": `first --run ID [--desktop] [--input-file FILE]
` + inputUsage + ` Sends the first round, which may be billed,
unless prefetch already did. Then shows the answers.
  Plan, review   {"host_draft":"your independent draft"}
  Review table   {"host_draft":"...","host_plan":"proposed fix","scores":{"safety":70,"speed":55}}`,
	"discuss": `discuss --run ID [--desktop] [--input-file FILE]
` + inputUsage + ` Sends one round, which may be billed.
  {"claim":"one neutral question"}`,
	"rank": `rank --run ID [--desktop] [--input-file FILE]
` + inputUsage + ` Sends the blind ballots, which may be billed.
  {}`,
	"score": `score --run ID [--desktop] [--input-file FILE]
` + inputUsage + ` Sends the final ballots, which may be billed.
  {"base":"a leader from rank","combined":"your combined plan"}`,
}

func commandHelp(action string) (any, error) {
	if text, ok := commandUsage[action]; ok {
		return text, nil
	}
	if slices.Contains(strings.Fields("setup install update rollback uninstall version sandbox doctor verify benchmarks serve"), action) {
		return help, nil
	}
	return nil, fmt.Errorf("unknown command %q, see help", tail(action, 40))
}
func helpFlag(arg string) bool { return arg == "-h" || arg == "-help" || arg == "--help" }

// Turn a decoding error about a JSON field into the shape that it needs.
func fieldShape(err error) error {
	var wrong *json.UnmarshalTypeError
	if !errors.As(err, &wrong) {
		return err
	}
	switch field, _, _ := strings.Cut(wrong.Field, "."); field {
	case "rubric":
		return errors.New("rubric must map each criterion to its weight, for example " + rubricExample)
	case "scores":
		return errors.New(`scores must map each rubric criterion to a number from 0 to 100, for example "scores":{"safety":70,"speed":55}`)
	}
	return err
}

var mention = regexp.MustCompile(`\\?\*(?:plan|review)\b(?:[ \t]+[a-z]+)*`)

// Say why a message was refused. This never widens what parse accepts. It
// suggests only a command that parse accepts on its own, without the words
// around it, and leaves the decision to the user.
func refusal(host, raw string) error {
	explain := func(format string, args ...any) error {
		return fmt.Errorf("%w: "+format, append([]any{errCommand}, args...)...)
	}
	if !slices.Contains(hosts, host) {
		return explain("use --host codex, claude or antigravity")
	}
	s := strings.TrimSpace(raw)
	found := mention.FindAllString(s, -1)
	if len(found) == 0 {
		return explain("the message has to contain *plan or *review")
	}
	if len(found) > 1 {
		return explain("the message contains more than one shortcut. Nothing was started. Send one at a time")
	}
	words := strings.Fields(strings.TrimPrefix(found[0], `\`))
	n := len(words)
	for ; n > 1; n-- {
		if _, err := parse(host, strings.Join(words[:n], " ")); err == nil {
			break
		}
	}
	valid := strings.Join(words[:n], " ")
	if s == found[0] && n < len(words) {
		return explain("%s. Nothing was started. Without it, the user can send exactly this: %s", misfit(host, words[:n], words[n]), valid)
	}
	return explain("it has to be the whole message. Nothing was started. If this was a request, the user can send exactly this: %s", valid)
}

// Explain why word cannot follow a valid command.
func misfit(host string, valid []string, word string) string {
	family := word
	if name := prefs.Defaults[word]; name != "" {
		family = name
	}
	tool := prefs.Families[family]
	has := func(w string) bool { return slices.Contains(valid, w) }
	reviewer := func(w string) bool { return prefs.Families[w] != "" || prefs.Defaults[w] != "" }
	named := slices.ContainsFunc(valid[1:], reviewer)
	switch {
	case tool == host:
		return word + " belongs to the current host. Name a reviewer from another tool"
	case has("max") && (tool != "" || word == "auto"), word == "max" && (named || has("auto")):
		return "max already selects the reviewers. Combine it only with discuss and table"
	case tool != "":
		return word + " is already selected. Name each reviewer once"
	case has(word) && slices.Contains([]string{"max", "discuss", "table", "auto"}, word):
		return word + " appears twice"
	case word == "medium" && reviewer(valid[len(valid)-1]):
		return valid[len(valid)-1] + " does not support medium. Use high or xhigh"
	case word == "medium" || word == "high" || word == "xhigh":
		return "put " + word + " directly after the name of a reviewer"
	}
	return fmt.Sprintf("%q is not an option. Use reviewer names with an optional medium, high or xhigh, and discuss, table, auto or max", tail(word, 24))
}
