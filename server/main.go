package main

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"sync"
	"time"
)

// --- CONFIGURATION --
const (
	FilePort      = "8080"        // Port for HTTP (File transfer & UI)
	DiscoveryPort = "9999"        // Port for UDP (Discovery)
	SharedFolder  = "./shared"    // Folder to share files from
)

// --- DATA STRUCTURES ---

// Peer represents another device found on the network
type Peer struct {
	Name string `json:"name"`
	IP   string `json:"ip"`
	LastSeen time.Time `json:"-"`
}

// PeerMap is a thread-safe map to store discovered devices
var (
	peers      = make(map[string]Peer)
	peersMutex sync.Mutex
	myHostname string
)

// --- MAIN ---

func main() {
	// 1. Setup Shared Folder
	os.MkdirAll(SharedFolder, os.ModePerm)
	
	var err error
	myHostname, err = os.Hostname()
	if err != nil {
		myHostname = "UnknownDevice"
	}

	// 2. Start Discovery (UDP) in background
	go startBroadcaster()
	go startListener()

	// 3. Start HTTP Server
	http.HandleFunc("/", uiHandler)           // The Web Interface
	http.HandleFunc("/peers", peersHandler)   // JSON list of found devices
	http.HandleFunc("/files", filesHandler)   // JSON list of my files
	
	// Serve files with CORS enabled (so other devices can download via JS)
	fs := http.FileServer(http.Dir(SharedFolder))
	http.Handle("/download/", http.StripPrefix("/download/", corsMiddleware(fs)))

	fmt.Printf("✅ Device '%s' is running.\n", myHostname)
	fmt.Printf("📂 Sharing folder: %s\n", SharedFolder)
	fmt.Printf("🌍 Open your browser at: http://localhost:%s\n", FilePort)
	
	// Listen on 0.0.0.0 to accept connections from outside
	panic(http.ListenAndServe(":"+FilePort, nil))
}

// --- DISCOVERY (UDP) ---

// startBroadcaster shouts "I am here" to the network every 3 seconds
func startBroadcaster() {
	// 255.255.255.255 is the "Broadcast Address" - it goes to everyone on the LAN
	addr, _ := net.ResolveUDPAddr("udp", "255.255.255.255:"+DiscoveryPort)
	conn, err := net.DialUDP("udp", nil, addr)
	if err != nil {
		fmt.Println("Error starting broadcaster:", err)
		return
	}
	defer conn.Close()

	for {
		// Send JSON: {"name": "MyLaptop"}
		msg := fmt.Sprintf(`{"name": "%s"}`, myHostname)
		conn.Write([]byte(msg))
		time.Sleep(3 * time.Second)
	}
}

// startListener listens for other devices shouting
func startListener() {
	addr, _ := net.ResolveUDPAddr("udp", ":"+DiscoveryPort)
	conn, err := net.ListenUDP("udp", addr)
	if err != nil {
		fmt.Println("Error starting listener:", err)
		return
	}
	defer conn.Close()

	buf := make([]byte, 1024)
	for {
		n, remoteAddr, err := conn.ReadFromUDP(buf)
		if err != nil {
			continue
		}

		// Don't add ourselves
		// Note: This check is simple. In complex networks, you might check IPs closer.
		// For now, if the hostname matches, we ignore it.
		var p Peer
		if err := json.Unmarshal(buf[:n], &p); err == nil {
			if p.Name != myHostname {
				p.IP = remoteAddr.IP.String()
				p.LastSeen = time.Now()
				
				peersMutex.Lock()
				peers[p.IP] = p
				peersMutex.Unlock()
			}
		}
	}
}

// --- HTTP HANDLERS ---

func peersHandler(w http.ResponseWriter, r *http.Request) {
	// Clean up old peers (if we haven't heard from them in 10 secs, they are gone)
	peersMutex.Lock()
	defer peersMutex.Unlock()

	var activePeers []Peer
	for ip, p := range peers {
		if time.Since(p.LastSeen) < 10*time.Second {
			activePeers = append(activePeers, p)
		} else {
			delete(peers, ip)
		}
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(activePeers)
}

func filesHandler(w http.ResponseWriter, r *http.Request) {
	enableCors(w) // Allow others to read this list
	
	entries, _ := os.ReadDir(SharedFolder)
	var fileNames []string
	for _, entry := range entries {
		if !entry.IsDir() {
			fileNames = append(fileNames, entry.Name())
		}
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(fileNames)
}

// --- MIDDLEWARE & UI ---

func corsMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		enableCors(w)
		next.ServeHTTP(w, r)
	})
}

func enableCors(w http.ResponseWriter) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
}

func uiHandler(w http.ResponseWriter, r *http.Request) {
	// Serving HTML directly from string for single-file convenience
	http.ServeFile(w, r, "../index2.html")
}