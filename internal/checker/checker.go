package checker

import (
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/kevinburke/ssh_config"
	probing "github.com/prometheus-community/pro-bing"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
)

type Status string

const (
	StatusOk       Status = "OK"
	StatusCritical Status = "CRITICAL"
	StatusWarning  Status = "WARNING"
	StatusUnknown  Status = "UNKNOWN"
)

type CheckResult struct {
	Name    string        `json:"name"`
	Type    string        `json:"type"`
	Target  string        `json:"target"`
	Status  Status        `json:"status"`
	Latency time.Duration `json:"latency_ns"`
	Message string        `json:"message,omitempty"`
	Error   error         `json:"error,omitempty"`
}

func CheckICMP(name, target string, timeout time.Duration) CheckResult {
	pinger, err := probing.NewPinger(target)
	if err != nil {
		return CheckResult{Name: name, Type: "icmp", Target: target, Status: StatusCritical, Error: err}
	}
	pinger.Count = 1
	pinger.Timeout = timeout
	pinger.SetPrivileged(false)

	err = pinger.Run()
	if err != nil {
		return CheckResult{Name: name, Type: "icmp", Target: target, Status: StatusCritical, Error: err}
	}
	stats := pinger.Statistics()
	if stats.PacketsRecv > 0 {
		return CheckResult{Name: name, Type: "icmp", Target: target, Status: StatusOk, Latency: stats.AvgRtt, Message: fmt.Sprintf("RTT: %v", stats.AvgRtt)}
	}
	return CheckResult{Name: name, Type: "icmp", Target: target, Status: StatusCritical, Error: fmt.Errorf("timeout")}
}

func CheckTCP(name, target string, port int, timeout time.Duration) CheckResult {
	addr := fmt.Sprintf("%s:%d", target, port)
	start := time.Now()
	conn, err := net.DialTimeout("tcp", addr, timeout)
	latency := time.Since(start)
	if err != nil {
		return CheckResult{Name: name, Type: "tcp", Target: target, Status: StatusCritical, Latency: latency, Error: err}
	}
	conn.Close()
	return CheckResult{Name: name, Type: "tcp", Target: target, Status: StatusOk, Latency: latency, Message: "Connected"}
}

func CheckHTTP(name, target string, timeout time.Duration) CheckResult {
	client := http.Client{Timeout: timeout}
	start := time.Now()
	resp, err := client.Get(target)
	latency := time.Since(start)
	if err != nil {
		return CheckResult{Name: name, Type: "http", Target: target, Status: StatusCritical, Latency: latency, Error: err}
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusOK {
		return CheckResult{Name: name, Type: "http", Target: target, Status: StatusOk, Latency: latency, Message: "200 OK"}
	}
	return CheckResult{Name: name, Type: "http", Target: target, Status: StatusWarning, Latency: latency, Message: fmt.Sprintf("Status: %d", resp.StatusCode)}
}

func CheckRAID(name, target, user, keyPath string, timeout time.Duration) CheckResult {
	start := time.Now()
	output, err := runSSHCommand(target, user, keyPath, "cat /proc/mdstat", timeout)
	latency := time.Since(start)
	if err != nil {
		return CheckResult{Name: name, Type: "raid", Target: target, Status: StatusCritical, Latency: latency, Error: err}
	}

	if strings.Contains(output, "_") {
		return CheckResult{Name: name, Type: "raid", Target: target, Status: StatusCritical, Latency: latency, Message: "Degraded", Error: fmt.Errorf("degraded array found")}
	}
	if !strings.Contains(output, "[") || !strings.Contains(output, "U") {
		return CheckResult{Name: name, Type: "raid", Target: target, Status: StatusWarning, Latency: latency, Message: "No active arrays"}
	}

	return CheckResult{Name: name, Type: "raid", Target: target, Status: StatusOk, Latency: latency, Message: "Healthy"}
}

func CheckDisk(name, target, user, keyPath, path string, timeout time.Duration) CheckResult {
	output, err := runSSHCommand(target, user, keyPath, fmt.Sprintf("df -Ph %s | tail -1", path), timeout)
	if err != nil {
		return CheckResult{Name: name, Type: "disk", Target: target, Status: StatusCritical, Error: err}
	}

	fields := strings.Fields(output)
	if len(fields) < 5 {
		return CheckResult{Name: name, Type: "disk", Target: target, Status: StatusUnknown, Error: fmt.Errorf("invalid df output: %s", output)}
	}

	usageStr := strings.TrimSuffix(fields[4], "%")
	var usage int
	_, err = fmt.Sscanf(usageStr, "%d", &usage)
	if err != nil {
		return CheckResult{Name: name, Type: "disk", Target: target, Status: StatusUnknown, Error: fmt.Errorf("parse usage '%s': %v", usageStr, err)}
	}

	status := StatusOk
	if usage > 90 {
		status = StatusCritical
	} else if usage > 80 {
		status = StatusWarning
	}

	return CheckResult{Name: name, Type: "disk", Target: target + ":" + path, Status: status, Message: fmt.Sprintf("%d%% used (%s free)", usage, fields[3])}
}

func CheckSystem(name, target, user, keyPath string, timeout time.Duration) CheckResult {
	cmd := "uptime && free -m | awk '/Mem:/ {printf \"Mem: %.1f%%\", $3/$2 * 100}' && sensors 2>/dev/null | grep 'Core 0' | head -1 | awk '{print $3}'"
	output, err := runSSHCommand(target, user, keyPath, cmd, timeout)
	if err != nil {
		return CheckResult{Name: name, Type: "system", Target: target, Status: StatusCritical, Error: err}
	}

	summary := strings.ReplaceAll(strings.TrimSpace(output), "\n", " | ")
	return CheckResult{Name: name, Type: "system", Target: target, Status: StatusOk, Message: summary}
}

func CheckDocker(name, target, user, keyPath, container string, timeout time.Duration) CheckResult {
	cmd := fmt.Sprintf("docker ps -a --format '{{.Names}} {{.Status}}' | grep -i '^%s '", container)
	output, err := runSSHCommand(target, user, keyPath, cmd, timeout)
	
	if err != nil && strings.Contains(output, "permission denied") {
		cmd = "sudo " + cmd
		output, err = runSSHCommand(target, user, keyPath, cmd, timeout)
	}

	if err != nil || strings.TrimSpace(output) == "" {
		return CheckResult{
			Name:   name,
			Type:   "docker",
			Target: target + ":" + container,
			Status: StatusCritical,
			Message: "Container not found (case-insensitive)",
			Error:  err,
		}
	}

	fields := strings.Fields(strings.TrimSpace(output))
	if len(fields) < 2 {
		return CheckResult{Name: name, Type: "docker", Target: target, Status: StatusUnknown, Message: "Unexpected docker output"}
	}

	status := strings.ToLower(fields[1])
	if status == "up" {
		msg := "Running"
		if strings.Contains(strings.ToLower(output), "(healthy)") {
			msg = "Healthy"
		}
		return CheckResult{Name: name, Type: "docker", Target: target + ":" + fields[0], Status: StatusOk, Message: msg}
	}
	
	return CheckResult{Name: name, Type: "docker", Target: target + ":" + fields[0], Status: StatusCritical, Message: strings.Join(fields[1:], " ")}
}

func CheckUpdates(name, target, user, keyPath string, ignoreESM, ignorePhased bool, timeout time.Duration) CheckResult {
	cmd := "/usr/lib/update-notifier/apt-check --human-readable 2>/dev/null"
	output, err := runSSHCommand(target, user, keyPath, cmd, timeout)
	
	if err != nil || strings.TrimSpace(output) == "" {
		cmd = "apt-get -s upgrade 2>/dev/null | grep \"^Inst\" | wc -l"
		output, err = runSSHCommand(target, user, keyPath, cmd, timeout)
		if err != nil {
			return CheckResult{Name: name, Type: "updates", Target: target, Status: StatusUnknown, Error: err}
		}
		count := strings.TrimSpace(output)
		if count == "0" || count == "" {
			return CheckResult{Name: name, Type: "updates", Target: target, Status: StatusOk, Message: "0 actionable updates available"}
		}
		return CheckResult{Name: name, Type: "updates", Target: target, Status: StatusWarning, Message: fmt.Sprintf("%s updates available", count)}
	}

	lines := strings.Split(strings.TrimSpace(output), "\n")
	var status Status = StatusOk
	var summary []string

	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		
		if ignoreESM && (strings.Contains(line, "Ubuntu Pro") || strings.Contains(line, "ESM")) {
			continue
		}

		if ignorePhased && (strings.Contains(line, "can not be applied immediately") || strings.Contains(line, "phased")) {
			continue
		}
		
		summary = append(summary, line)
		
		fields := strings.Fields(line)
		if len(fields) > 0 {
			count := 0
			fmt.Sscanf(fields[0], "%d", &count)
			if count > 0 {
				status = StatusWarning
			}
		}
	}

	if len(summary) == 0 {
		return CheckResult{Name: name, Type: "updates", Target: target, Status: StatusOk, Message: "0 actionable updates available"}
	}

	return CheckResult{Name: name, Type: "updates", Target: target, Status: status, Message: strings.Join(summary, " | ")}
}

func CheckSystemd(name, target, user, keyPath, service string, timeout time.Duration) CheckResult {
	cmd := fmt.Sprintf("systemctl is-active %s", service)
	output, err := runSSHCommand(target, user, keyPath, cmd, timeout)
	statusText := strings.TrimSpace(output)
	
	if err == nil && statusText == "active" {
		return CheckResult{Name: name, Type: "systemd", Target: target + ":" + service, Status: StatusOk, Message: "Active"}
	}
	return CheckResult{Name: name, Type: "systemd", Target: target + ":" + service, Status: StatusCritical, Message: statusText, Error: err}
}

func CheckSMART(name, target, user, keyPath, device string, timeout time.Duration) CheckResult {
	cmd := fmt.Sprintf("sudo smartctl -A %s", device)
	output, err := runSSHCommand(target, user, keyPath, cmd, timeout)
	if err != nil {
		return CheckResult{
			Name:   name,
			Type:   "smart",
			Target: target + ":" + device,
			Status: StatusUnknown,
			Error:  fmt.Errorf("%v: %s", err, strings.TrimSpace(output)),
		}
	}

	lines := strings.Split(output, "\n")
	usage := -1

	for _, line := range lines {
		if strings.Contains(line, "Percentage Used:") {
			fields := strings.Fields(line)
			if len(fields) >= 3 {
				fmt.Sscanf(strings.TrimSuffix(fields[2], "%"), "%d", &usage)
			}
		}
		if strings.Contains(line, "Wear_Leveling_Count") || strings.Contains(line, "Percent_Lifetime_Remain") {
			fields := strings.Fields(line)
			if len(fields) >= 4 {
				remain := 0
				fmt.Sscanf(fields[3], "%d", &remain)
				usage = 100 - remain
			}
		}
	}

	if usage == -1 {
		return CheckResult{Name: name, Type: "smart", Target: target + ":" + device, Status: StatusUnknown, Message: "Wear attribute not found"}
	}

	status := StatusOk
	if usage > 90 {
		status = StatusCritical
	} else if usage > 80 {
		status = StatusWarning
	}

	return CheckResult{Name: name, Type: "smart", Target: target + ":" + device, Status: status, Message: fmt.Sprintf("%d%% life used", usage)}
}

func CheckGPU(name, target, user, keyPath string, timeout time.Duration) CheckResult {
	cmd := "nvidia-smi --query-gpu=memory.used,memory.total,temperature.gpu,utilization.gpu --format=csv,noheader,nounits"
	output, err := runSSHCommand(target, user, keyPath, cmd, timeout)
	if err != nil {
		return CheckResult{Name: name, Type: "gpu", Target: target, Status: StatusUnknown, Message: "No NVIDIA GPU found", Error: err}
	}

	fields := strings.Split(strings.TrimSpace(output), ", ")
	if len(fields) < 4 {
		return CheckResult{Name: name, Type: "gpu", Target: target, Status: StatusUnknown, Message: "Malformed GPU data"}
	}

	msg := fmt.Sprintf("Mem: %s/%sMB | Temp: %sC | Load: %s%%", fields[0], fields[1], fields[2], fields[3])
	return CheckResult{Name: name, Type: "gpu", Target: target, Status: StatusOk, Message: msg}
}

func CheckReboot(name, target, user, keyPath string, timeout time.Duration) CheckResult {
	cmd := "[ -f /var/run/reboot-required ] && echo 'YES' || echo 'NO'"
	output, err := runSSHCommand(target, user, keyPath, cmd, timeout)
	if err != nil {
		return CheckResult{Name: name, Type: "reboot", Target: target, Status: StatusCritical, Error: err}
	}

	if strings.TrimSpace(output) == "YES" {
		return CheckResult{Name: name, Type: "reboot", Target: target, Status: StatusWarning, Message: "Reboot Required"}
	}
	return CheckResult{Name: name, Type: "reboot", Target: target, Status: StatusOk, Message: "No reboot needed"}
}

func CheckKernel(name, target, user, keyPath string, timeout time.Duration) CheckResult {
	cmd := "sudo journalctl -k --since '1 hour ago' | grep -Ei 'I/O error|OOM-kill|Hardware Error|Read-only file system' | tail -n 1"
	output, err := runSSHCommand(target, user, keyPath, cmd, timeout)
	if err != nil {
		return CheckResult{Name: name, Type: "kernel", Target: target, Status: StatusOk, Message: "No errors (last 1h)"}
	}

	out := strings.TrimSpace(output)
	if out != "" {
		return CheckResult{Name: name, Type: "kernel", Target: target, Status: StatusCritical, Message: "Recent Kernel Error!", Error: fmt.Errorf(out)}
	}
	return CheckResult{Name: name, Type: "kernel", Target: target, Status: StatusOk, Message: "No errors (last 1h)"}
}

func CheckNetwork(name, target, user, keyPath, iface string, timeout time.Duration) CheckResult {
	if iface == "" {
		detectCmd := "ip route | grep '^default' | awk '{print $5}' | head -n 1"
		detected, err := runSSHCommand(target, user, keyPath, detectCmd, timeout)
		if err != nil || strings.TrimSpace(detected) == "" {
			iface = "eth0"
		} else {
			iface = strings.TrimSpace(detected)
		}
	}

	cmd := fmt.Sprintf("grep '%s' /proc/net/dev | awk '{print $2 \" \" $10}'; sleep 1; grep '%s' /proc/net/dev | awk '{print $2 \" \" $10}'", iface, iface)
	output, err := runSSHCommand(target, user, keyPath, cmd, timeout)
	if err != nil {
		return CheckResult{Name: name, Type: "network", Target: target, Status: StatusUnknown, Error: err}
	}

	lines := strings.Split(strings.TrimSpace(output), "\n")
	if len(lines) < 2 {
		return CheckResult{Name: name, Type: "network", Target: target, Status: StatusUnknown, Message: "Interface not found"}
	}

	var rx1, tx1, rx2, tx2 int64
	fmt.Sscanf(lines[0], "%d %d", &rx1, &tx1)
	fmt.Sscanf(lines[1], "%d %d", &rx2, &tx2)

	rxBps := rx2 - rx1
	txBps := tx2 - tx1

	msg := fmt.Sprintf("RX: %.2f MB/s | TX: %.2f MB/s", float64(rxBps)/1024/1024, float64(txBps)/1024/1024)
	return CheckResult{Name: name, Type: "network", Target: target + ":" + iface, Status: StatusOk, Message: msg}
}

var (
	sshCache sync.Map // map[string]*ssh.Client
)

func runSSHCommand(target, user, keyPath, cmd string, timeout time.Duration) (string, error) {
	cacheKey := fmt.Sprintf("%s@%s", user, target)
	
	var client *ssh.Client
	if val, ok := sshCache.Load(cacheKey); ok {
		client = val.(*ssh.Client)
		_, _, err := client.SendRequest("keepalive@openssh.com", true, nil)
		if err != nil {
			client.Close()
			sshCache.Delete(cacheKey)
			client = nil
		}
	}

	if client == nil {
		home, _ := os.UserHomeDir()
		var authMethods []ssh.AuthMethod
		var loadedKeys []string

		sshConfigFile := filepath.Join(home, ".ssh", "config")
		var identities []string
		if f, err := os.Open(sshConfigFile); err == nil {
			if cfg, err := ssh_config.Decode(f); err == nil {
				identities, _ = cfg.GetAll(target, "IdentityFile")
			}
			f.Close()
		}

		keysToTry := identities
		if keyPath != "" {
			keysToTry = append(keysToTry, keyPath)
		}
		keysToTry = append(keysToTry, 
			filepath.Join(home, ".ssh", "new_cottage"),
			filepath.Join(home, ".ssh", "fettle_key"),
			filepath.Join(home, ".ssh", "id_ed25519"),
			filepath.Join(home, ".ssh", "id_rsa"),
		)

		var signers []ssh.Signer
		for _, k := range keysToTry {
			if strings.HasPrefix(k, "~/") {
				k = filepath.Join(home, k[2:])
			}
			key, err := os.ReadFile(k)
			if err != nil {
				continue
			}
			signer, err := ssh.ParsePrivateKey(key)
			if err != nil {
				continue
			}
			signers = append(signers, signer)
			loadedKeys = append(loadedKeys, filepath.Base(k))
		}

		if len(signers) > 0 {
			authMethods = append(authMethods, ssh.PublicKeys(signers...))
		}

		if sock := os.Getenv("SSH_AUTH_SOCK"); sock != "" {
			if conn, err := net.Dial("unix", sock); err == nil {
				agentClient := agent.NewClient(conn)
				authMethods = append(authMethods, ssh.PublicKeysCallback(agentClient.Signers))
				loadedKeys = append(loadedKeys, "ssh-agent")
			}
		}

		if len(authMethods) == 0 {
			return "", fmt.Errorf("no SSH keys found (tried: %v)", keysToTry)
		}

		config := &ssh.ClientConfig{
			User:            user,
			Auth:            authMethods,
			HostKeyCallback: ssh.InsecureIgnoreHostKey(),
			Timeout:         timeout,
			HostKeyAlgorithms: []string{
				ssh.KeyAlgoED25519,
				ssh.KeyAlgoRSASHA256,
				ssh.KeyAlgoRSASHA512,
			},
		}

		var dialErr error
		client, dialErr = ssh.Dial("tcp", target+":22", config)
		if dialErr != nil {
			return "", fmt.Errorf("auth failed for %s (tried keys: %v): %v", user, loadedKeys, dialErr)
		}
		sshCache.Store(cacheKey, client)
	}

	session, err := client.NewSession()
	if err != nil {
		sshCache.Delete(cacheKey)
		return "", err
	}
	defer session.Close()

	out, err := session.CombinedOutput(cmd)
	return string(out), err
}
