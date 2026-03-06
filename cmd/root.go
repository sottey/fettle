package cmd

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/spf13/cobra"
	"github.com/sottey/fettle/internal/checker"
	"github.com/sottey/fettle/internal/config"
	"github.com/sottey/fettle/internal/notifier"
	"github.com/sottey/fettle/internal/state"
	"github.com/sottey/fettle/internal/ui"
)

var (
	watch        bool
	sortBy       string
	duration     int
	height       int
	timeout      int
	width        int
	jsonOutput   bool
	notify       bool
	webhookURL   string
	nFailures    int
	cooldown     int
	serverFilter string
	typeFilter   string
	serverMode   bool
	port         int
	clearScreen  bool
)

var rootCmd = &cobra.Command{
	Use:   "fettle",
	Short: "A high-precision status monitoring tool",
	Run: func(cmd *cobra.Command, args []string) {
		cfg, err := config.Load()
		if err != nil {
			fmt.Printf("Error loading config: %v\n", err)
			os.Exit(1)
		}

		// Filter servers and checks based on flags
		var serversToCheck []config.ServerConfig
		sFilter := strings.ToLower(serverFilter)
		tFilter := strings.ToLower(typeFilter)

		for _, s := range cfg.Servers {
			matchServer := serverFilter == "" ||
				strings.Contains(strings.ToLower(s.Name), sFilter) ||
				strings.Contains(strings.ToLower(s.Target), sFilter)

			if matchServer {
				serverCopy := s
				var filteredChecks []config.CheckConfig
				for _, c := range s.Checks {
					if typeFilter == "" || strings.ToLower(c.Type) == tFilter {
						filteredChecks = append(filteredChecks, c)
					}
				}
				if len(filteredChecks) > 0 {
					serverCopy.Checks = filteredChecks
					serversToCheck = append(serversToCheck, serverCopy)
				}
			}
		}

		if len(serversToCheck) == 0 {
			fmt.Println("No checks matched the specified filters.")
			return
		}

		interval := time.Duration(duration) * time.Second
		to := time.Duration(timeout) * time.Second
		nfChanged := cmd.Flags().Changed("alert-failures")
		cdChanged := cmd.Flags().Changed("alert-cooldown")

		refreshFunc := func(p *tea.Program) []checker.CheckResult {
			return runHierarchicalChecks(serversToCheck, p, to)
		}

		if jsonOutput {
			results := refreshFunc(nil)
			sortResults(results, sortBy)
			processNotifications(results, cfg, nfChanged, cdChanged)
			out, _ := json.MarshalIndent(results, "", "  ")
			fmt.Println(string(out))
			return
		}

		if serverMode {
			fmt.Printf("Starting Fettle in Server Mode on port %d...\n", port)
			resultsMutex := sync.RWMutex{}
			var latestResults []checker.CheckResult

			go func() {
				for {
					results := refreshFunc(nil)
					sortResults(results, sortBy)
					processNotifications(results, cfg, nfChanged, cdChanged)
					resultsMutex.Lock()
					latestResults = results
					resultsMutex.Unlock()
					time.Sleep(interval)
				}
			}()

			http.HandleFunc("/status", func(w http.ResponseWriter, r *http.Request) {
				resultsMutex.RLock()
				data := make([]checker.CheckResult, len(latestResults))
				copy(data, latestResults)
				resultsMutex.RUnlock()

				q := r.URL.Query()
				sParam := strings.ToLower(q.Get("server"))
				tParam := strings.ToLower(q.Get("type"))

				if sParam != "" || tParam != "" {
					var filtered []checker.CheckResult
					for _, res := range data {
						matchServer := sParam == "" || strings.Contains(strings.ToLower(res.Name), sParam)
						matchType := tParam == "" || strings.Contains(strings.ToLower(res.Name), tParam)
						if matchServer && matchType {
							filtered = append(filtered, res)
						}
					}
					data = filtered
				}
				w.Header().Set("Content-Type", "application/json")
				json.NewEncoder(w).Encode(data)
			})

			if err := http.ListenAndServe(fmt.Sprintf(":%d", port), nil); err != nil {
				os.Exit(1)
			}
			return
		}

		if watch {
			results := refreshFunc(nil)
			sortResults(results, sortBy)
			processNotifications(results, cfg, nfChanged, cdChanged)

			refreshTrigger := make(chan bool, 1)
			m := ui.Model{
				Results:     results,
				Watching:    true,
				Interval:    interval,
				MaxHeight:   height,
				TotalWidth:  width,
				RefreshChan: refreshTrigger,
				Clear:       clearScreen,
			}
			p := tea.NewProgram(m)

			go func() {
				go func() {
					for {
						time.Sleep(interval)
						refreshTrigger <- true
					}
				}()
				for range refreshTrigger {
					results := refreshFunc(p)
					sortResults(results, sortBy)
					processNotifications(results, cfg, nfChanged, cdChanged)
					p.Send(ui.UpdateResultsMsg(results))
				}
			}()

			if _, err := p.Run(); err != nil {
				os.Exit(1)
			}
		} else {
			results := refreshFunc(nil)
			sortResults(results, sortBy)
			processNotifications(results, cfg, nfChanged, cdChanged)
			m := ui.Model{
				Results:    results,
				MaxHeight:  len(results),
				TotalWidth: width,
			}
			fmt.Println(m.View())
		}
	},
}

func runHierarchicalChecks(servers []config.ServerConfig, p *tea.Program, to time.Duration) []checker.CheckResult {
	var allResults []checker.CheckResult
	var mu sync.Mutex
	var wg sync.WaitGroup

	for _, s := range servers {
		wg.Add(1)
		go func(srv config.ServerConfig) {
			defer wg.Done()

			hostDown := false
			var serverResults []checker.CheckResult

			var icmpCheck *config.CheckConfig
			for i, c := range srv.Checks {
				if c.Type == "icmp" {
					icmpCheck = &srv.Checks[i]
					break
				}
			}

			if icmpCheck != nil {
				if p != nil {
					p.Send(ui.LoadingMsg(srv.Name + ": UP"))
				}
				res := performCheckWithInheritance(*icmpCheck, srv, to)
				serverResults = append(serverResults, res)
				if res.Status == checker.StatusCritical {
					hostDown = true
				}
			}

			for _, c := range srv.Checks {
				if c.Type == "icmp" {
					continue
				}

				var res checker.CheckResult
				if hostDown {
					res = checker.CheckResult{
						Name:    srv.Name + ": " + getCheckName(c),
						Type:    c.Type,
						Target:  srv.Target,
						Status:  checker.StatusUnknown,
						Message: "Skipped (Host Down)",
					}
				} else {
					if p != nil {
						p.Send(ui.LoadingMsg(srv.Name + ": " + getCheckName(c)))
					}
					res = performCheckWithInheritance(c, srv, to)
				}
				serverResults = append(serverResults, res)
			}

			mu.Lock()
			allResults = append(allResults, serverResults...)
			mu.Unlock()
		}(s)
	}

	wg.Wait()
	return allResults
}

func getCheckName(c config.CheckConfig) string {
	if c.Name != "" {
		return c.Name
	}
	return strings.ToUpper(c.Type)
}

func performCheckWithInheritance(c config.CheckConfig, s config.ServerConfig, to time.Duration) checker.CheckResult {
	target := s.Target
	if c.Target != "" {
		target = c.Target
	}
	user := s.User
	if c.User != "" {
		user = c.User
	}
	key := s.Key
	if c.Key != "" {
		key = c.Key
	}
	ignoreESM := s.IgnoreESM
	if c.IgnoreESM != nil {
		ignoreESM = *c.IgnoreESM
	}
	ignorePhased := s.IgnorePhased
	if c.IgnorePhased != nil {
		ignorePhased = *c.IgnorePhased
	}

	name := s.Name + ": " + getCheckName(c)

	switch c.Type {
	case "icmp":
		return checker.CheckICMP(name, target, to)
	case "tcp":
		return checker.CheckTCP(name, target, c.Port, to)
	case "http":
		return checker.CheckHTTP(name, target, to)
	case "raid":
		return checker.CheckRAID(name, target, user, key, to)
	case "disk":
		return checker.CheckDisk(name, target, user, key, c.Path, to)
	case "system":
		return checker.CheckSystem(name, target, user, key, to)
	case "docker":
		return checker.CheckDocker(name, target, user, key, c.Container, to)
	case "updates":
		return checker.CheckUpdates(name, target, user, key, ignoreESM, ignorePhased, to)
	case "systemd":
		return checker.CheckSystemd(name, target, user, key, c.Service, to)
	case "smart":
		return checker.CheckSMART(name, target, user, key, c.Device, to)
	case "gpu":
		return checker.CheckGPU(name, target, user, key, to)
	case "reboot":
		return checker.CheckReboot(name, target, user, key, to)
	case "kernel":
		return checker.CheckKernel(name, target, user, key, to)
	case "network":
		return checker.CheckNetwork(name, target, user, key, c.Interface, to)
	default:
		return checker.CheckResult{
			Name:   name,
			Target: target,
			Status: checker.StatusUnknown,
			Error:  fmt.Errorf("unknown type: %s", c.Type),
		}
	}
}

func Execute() {
	if err := rootCmd.Execute(); err != nil {
		fmt.Println(err)
		os.Exit(1)
	}
}

func init() {
	rootCmd.Flags().BoolVarP(&watch, "watch", "w", false, "auto-refresh mode")
	rootCmd.Flags().BoolVarP(&jsonOutput, "json", "j", false, "output results in JSON format")
	rootCmd.Flags().StringVarP(&sortBy, "sort", "s", "none", "sort by: name, target, status, or none")
	rootCmd.Flags().IntVarP(&duration, "duration", "d", 30, "seconds between refresh")
	rootCmd.Flags().IntVarP(&height, "height", "H", 30, "display height in lines")
	rootCmd.Flags().IntVarP(&timeout, "timeout", "t", 5, "timeout in seconds for each check")
	rootCmd.Flags().IntVarP(&width, "width", "W", 150, "display width in characters")
	rootCmd.Flags().BoolVarP(&notify, "notify", "n", false, "enable webhook notifications")
	rootCmd.Flags().StringVar(&webhookURL, "webhook-url", "", "URL for webhook notifications")
	rootCmd.Flags().IntVar(&nFailures, "alert-failures", 2, "number of consecutive failures before alerting")
	rootCmd.Flags().IntVar(&cooldown, "alert-cooldown", 60, "minutes between alerts for the same service")
	rootCmd.Flags().StringVarP(&serverFilter, "server", "S", "", "filter by server name or target IP")
	rootCmd.Flags().StringVarP(&typeFilter, "type", "T", "", "filter by check type (icmp, tcp, http, docker, etc.)")
	rootCmd.Flags().BoolVar(&serverMode, "server-mode", false, "run in server mode (headless API)")
	rootCmd.Flags().IntVar(&port, "port", 8080, "port to listen on in server mode")
	rootCmd.Flags().BoolVar(&clearScreen, "clear", false, "clear screen before refresh in watch mode")
}

func processNotifications(results []checker.CheckResult, cfg *config.Config, nfChanged, cdChanged bool) {
	if !notify && cfg.Alerts.WebhookURL == "" {
		return
	}

	url := webhookURL
	if url == "" {
		url = cfg.Alerts.WebhookURL
	}
	if url == "" {
		return
	}

	nf := nFailures
	if !nfChanged && cfg.Alerts.Failures > 0 {
		nf = cfg.Alerts.Failures
	}

	cd := cooldown
	if !cdChanged && cfg.Alerts.Cooldown > 0 {
		cd = cfg.Alerts.Cooldown
	}

	s, _ := state.Load()
	for _, res := range results {
		cs := s.Checks[res.Name]
		shouldNotify := false
		isRecovery := false

		if res.Status == checker.StatusCritical {
			cs.ConsecutiveFailures++
			if cs.ConsecutiveFailures == nf {
				shouldNotify = true
			} else if cs.ConsecutiveFailures > nf {
				if time.Since(cs.LastNotified) > time.Duration(cd)*time.Minute {
					shouldNotify = true
				}
			}
		} else if res.Status == checker.StatusOk {
			if cs.LastStatus == checker.StatusCritical && cs.ConsecutiveFailures >= nf {
				shouldNotify = true
				isRecovery = true
			}
			cs.ConsecutiveFailures = 0
		}

		if shouldNotify {
			_ = notifier.Notify(url, res, isRecovery)
			cs.LastNotified = time.Now()
		}

		cs.LastStatus = res.Status
		s.Checks[res.Name] = cs
	}
	_ = s.Save()
}

func sortResults(results []checker.CheckResult, mode string) {
	switch mode {
	case "name":
		sort.SliceStable(results, func(i, j int) bool { return results[i].Name < results[j].Name })
	case "target":
		sort.SliceStable(results, func(i, j int) bool { return results[i].Target < results[j].Target })
	case "status":
		priority := map[checker.Status]int{
			checker.StatusCritical: 0,
			checker.StatusWarning:  1,
			checker.StatusOk:       2,
			checker.StatusUnknown:  3,
		}
		sort.SliceStable(results, func(i, j int) bool {
			return priority[results[i].Status] < priority[results[j].Status]
		})
	}
}
