package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net"
	"os"
	"strings"
	"time"

	"github.com/gorilla/websocket"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

const serviceName = "LabManagerAgent"

type labService struct {
	serverURL string
}

func (s *labService) Execute(args []string, r <-chan svc.ChangeRequest, changes chan<- svc.Status) (bool, uint32) {
	changes <- svc.Status{State: svc.StartPending}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	go StartProcessBlocker(ctx)
	go runSocketIOClient(ctx, s.serverURL)

	changes <- svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown}

	for c := range r {
		switch c.Cmd {
		case svc.Interrogate:
			changes <- c.CurrentStatus
		case svc.Stop, svc.Shutdown:
			changes <- svc.Status{State: svc.StopPending}
			SetAntiTamper(false)
			cancel()
			return false, 0
		}
	}
	return false, 0
}

func runSocketIOClient(ctx context.Context, baseURL string) {
	wsURL := strings.TrimRight(baseURL, "/") + "/socket.io/?EIO=4&transport=websocket"
	hostname, _ := os.Hostname()
	ip := getLocalIP()
	clientID := fmt.Sprintf("%s-%s", hostname, ip)

	for {
		select {
		case <-ctx.Done():
			return
		default:
		}

		conn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
		if err != nil {
			time.Sleep(3 * time.Second)
			continue
		}

		_, _, _ = conn.ReadMessage()
		_ = conn.WriteMessage(websocket.TextMessage, []byte("40"))

		regPayload, _ := json.Marshal([]any{"register", map[string]string{
			"clientId": clientID,
			"hostname": hostname,
			"ip":       ip,
			"os":       "Windows",
		}})
		_ = conn.WriteMessage(websocket.TextMessage, append([]byte("42"), regPayload...))

		for {
			_, msg, err := conn.ReadMessage()
			if err != nil {
				_ = conn.Close()
				break
			}
			text := string(msg)
			if text == "2" {
				_ = conn.WriteMessage(websocket.TextMessage, []byte("3"))
				continue
			}
			if strings.HasPrefix(text, "42") {
				var evt []json.RawMessage
				if err := json.Unmarshal([]byte(text[2:]), &evt); err == nil && len(evt) >= 2 {
					var name string
					_ = json.Unmarshal(evt[0], &name)
					if name == "anti_tamper:toggle" {
						var p struct {
							Enabled bool `json:"enabled"`
						}
						if err := json.Unmarshal(evt[1], &p); err == nil {
							SetAntiTamper(p.Enabled)
							ack, _ := json.Marshal([]any{"anti_tamper:ack", map[string]any{
								"clientId": clientID,
								"enabled":  p.Enabled,
								"status":   "ok",
							}})
							_ = conn.WriteMessage(websocket.TextMessage, append([]byte("42"), ack...))
						}
					}
				}
			}
		}
		time.Sleep(3 * time.Second)
	}
}

func getLocalIP() string {
	conn, err := net.Dial("udp", "8.8.8.8:80")
	if err != nil {
		return "127.0.0.1"
	}
	defer conn.Close()
	return conn.LocalAddr().(*net.UDPAddr).IP.String()
}

func installService(serverURL string) error {
	exePath, err := os.Executable()
	if err != nil {
		return err
	}
	m, err := mgr.Connect()
	if err != nil {
		return err
	}
	defer m.Disconnect()

	s, err := m.CreateService(serviceName, exePath, mgr.Config{
		DisplayName: "LabManager Client Agent",
		StartType:   mgr.StartAutomatic,
	}, "-server", serverURL)
	if err != nil {
		return err
	}
	defer s.Close()

	_ = s.SetRecoveryActions([]mgr.RecoveryAction{
		{Type: mgr.ServiceRestart, Delay: 2 * time.Second},
	}, 86400)
	return s.Start()
}

func uninstallService() error {
	m, err := mgr.Connect()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	s, err := m.OpenService(serviceName)
	if err != nil {
		return err
	}
	defer s.Close()
	_, _ = s.Control(svc.Stop)
	return s.Delete()
}

func main() {
	serverURL := flag.String("server", "ws://127.0.0.1:3000", "Server WebSocket URL")
	install := flag.Bool("install", false, "Install and start Windows Service")
	uninstall := flag.Bool("uninstall", false, "Stop and uninstall Windows Service")
	debug := flag.Bool("debug", false, "Run interactively in console")
	flag.Parse()

	if *install {
		if err := installService(*serverURL); err != nil {
			log.Fatalf("Install failed: %v", err)
		}
		fmt.Println("Service installed & started.")
		return
	}
	if *uninstall {
		if err := uninstallService(); err != nil {
			log.Fatalf("Uninstall failed: %v", err)
		}
		fmt.Println("Service uninstalled.")
		return
	}
	if *debug {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		go StartProcessBlocker(ctx)
		runSocketIOClient(ctx, *serverURL)
		return
	}

	if err := svc.Run(serviceName, &labService{serverURL: *serverURL}); err != nil {
		log.Fatalf("Service run failed: %v", err)
	}
}
