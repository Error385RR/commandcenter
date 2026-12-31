// Command cc sends one command to the coordinator and waits for the outcome.
package cli

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	neturl "net/url"
	"os"
	"strings"
	"time"

	"commandcenter/internal/api"
	"commandcenter/internal/command"
	"commandcenter/internal/local"
)

var (
	client *http.Client
	url    string
)

func read(res *http.Response, err error) api.Reply {
	if err != nil {
		log.Fatal(err)
	}
	defer res.Body.Close()
	var reply api.Reply
	if err := json.NewDecoder(res.Body).Decode(&reply); err != nil {
		log.Fatal(res.Status)
	}
	return reply
}

// quote keeps arguments containing spaces together for the tokenizer.
func quote(args []string) string {
	out := make([]string, len(args))
	for i, a := range args {
		if strings.ContainsAny(a, " \t\n") {
			a = `"` + a + `"`
		}
		out[i] = a
	}
	return strings.Join(out, " ")
}

func Run(args []string) {
	flag.CommandLine = flag.NewFlagSet("ccctl", flag.ExitOnError)
	socket := flag.String("socket", local.DefaultSocket(), "coordinator's owner socket")
	flag.CommandLine.Parse(args)
	client, url = local.Client(*socket), "http://commandcenter/v1"
	if flag.Arg(0) == "admin" {
		admin(flag.Args()[1:])
		return
	}
	body, _ := json.Marshal(api.Submit{Text: quote(flag.Args())})
	reply := read(client.Post(url+"/commands", "application/json", bytes.NewReader(body)))

	for i := 0; i < 20 && reply.Command != nil && !done(reply.Command.Status); i++ {
		time.Sleep(500 * time.Millisecond)
		reply = read(client.Get(url + "/commands/" + reply.Command.ID))
	}
	out, _ := json.MarshalIndent(reply, "", "  ")
	fmt.Println(string(out))
	if reply.Error != "" {
		os.Exit(1)
	}
}

func done(s command.CommandStatus) bool {
	return len(command.GetTransitions()[s]) == 0
}

// admin handles: token, peers, approve ID KEY, reject ID, revoke ID, allow-requests DURATION, grant ID CAP, ungrant ID CAP,
// history, cancel COMMAND_ID (queued commands only).
func admin(args []string) {
	if len(args) == 0 {
		log.Fatal("usage: cc admin token|peers|capabilities|approve|reject|revoke|allow-requests DURATION|grant|ungrant|history|cancel|backup")
	}
	var res *http.Response
	var err error
	if args[0] == "peers" || args[0] == "history" {
		res, err = client.Get(url + "/admin/" + args[0])
	} else if args[0] == "capabilities" && len(args) > 1 {
		res, err = client.Get(url + "/admin/capabilities?device=" + neturl.QueryEscape(args[1]))
	} else {
		var a api.Action
		if args[0] == "allow-requests" {
			if len(args) != 2 {
				log.Fatal("usage: cc admin allow-requests DURATION")
			}
			a.Value = args[1]
		} else if len(args) > 1 {
			a.DeviceID = args[1]
			if len(args) > 2 {
				a.Value = args[2]
			}
		}
		body, _ := json.Marshal(a)
		res, err = client.Post(url+"/admin/"+args[0], "application/json", bytes.NewReader(body))
	}
	if err != nil {
		log.Fatal(err)
	}
	defer res.Body.Close()
	io.Copy(os.Stdout, res.Body)
	if res.StatusCode != http.StatusOK {
		os.Exit(1)
	}
}
