package desktop

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"strings"

	"larik/internal/desktop/rex"
)

// connState is how far a machine's connection got.
type connState int

const (
	connNone connState = iota
	connConnecting
	connReady
	connFailed
	connLost
	connDisconnecting
	connDisconnected
)

// hostConn is the connection to one machine's session server. The window
// shows one; the others stay connected, their programs running.
type hostConn struct {
	m      machine
	client *rex.Client
	hello  rex.Hello
	tunnel *rex.Tunnel
	state  connState
	err    string
	watch  sessionWatch
}

// remoteHome is the home directory of the machine the window shows when it
// is another one, for the paths shown and the directories new panes start
// in; "" for this machine.
var remoteHome string

// homeDir is the home directory of the machine the window shows.
func homeDir() string {
	if remoteHome != "" {
		return remoteHome
	}
	home, _ := os.UserHomeDir()
	return home
}

// connectMachine connects to a machine's session server; tests put their
// own in its place.
var connectMachine = func(m machine) (*rex.Client, *rex.Tunnel, error) {
	if !m.remote() {
		c, err := rex.Connect()
		return c, nil, err
	}
	return rex.ConnectRemote(context.Background(), m.Target, m.LarikPath)
}

// isRemote tells that the window shows another machine than this one.
func (a *App) isRemote() bool { return a.current != "" && a.current != localMachine }

// currentMachine is the machine the window shows.
func (a *App) currentMachine() machine {
	if h := a.hosts[a.current]; h != nil {
		return h.m
	}
	return machine{ID: localMachine, Name: thisMachine()}
}

// adoptLocal records the connection to this machine the window opened
// with, keeping those to others.
func (a *App) adoptLocal(client *rex.Client, hello rex.Hello) {
	if a.hosts == nil {
		a.hosts = map[string]*hostConn{}
	}
	h := &hostConn{m: machine{ID: localMachine, Name: thisMachine()}, client: client, hello: hello, state: connReady}
	a.hosts[localMachine] = h
	a.current, a.switching, remoteHome = localMachine, "", ""
	if client != nil {
		go a.watchHost(h)
		a.startWatch(h)
	}
}

// ready tells a connection the window can show.
func (h *hostConn) ready() bool {
	if h == nil || h.state != connReady || h.client == nil {
		return false
	}
	select {
	case <-h.client.Closed():
		return false
	default:
		return true
	}
}

// hostState is the state of a machine's connection, for the picker.
func (a *App) hostState(id string) (connState, string) {
	if h := a.hosts[id]; h != nil {
		return h.state, h.err
	}
	return connNone, ""
}

// switchMachine shows the machine id in the window, connecting to it first
// when it is not yet. A failure stays on the machine's row of the picker.
func (a *App) switchMachine(id string) {
	m, ok := a.machineByID(id)
	if !ok {
		return
	}
	h := a.hosts[id]
	if m.remote() {
		for _, closing := range a.hosts {
			if closing.m.Target == m.Target && closing.state == connDisconnecting {
				return
			}
		}
	}
	if h != nil && h.state == connReady {
		if id != a.current {
			a.showMachine(h)
		}
		return
	}
	if h != nil && h.state == connConnecting {
		a.switching = id
		return
	}
	previous := h
	h = &hostConn{m: m, state: connConnecting}
	if a.hosts == nil {
		a.hosts = map[string]*hostConn{}
	}
	a.hosts[id] = h
	a.switching = id
	go func() {
		if previous != nil && previous.tunnel != nil {
			previous.tunnel.Close()
		}
		client, tunnel, err := connectMachine(m)
		var hello rex.Hello
		if err == nil {
			hello, err = client.Hello()
			if err == nil && hello.Version != rex.ProtocolVersion {
				err = fmt.Errorf("the session server on %s speaks protocol %d, this app %d; update larik there", m.Name, hello.Version, rex.ProtocolVersion)
			}
			if err != nil {
				client.Close()
				if tunnel != nil {
					tunnel.Close()
				}
			}
		}
		a.onMain(func() {
			if a.hosts[id] != h {
				// Forgotten meanwhile, as the window closed.
				if err == nil {
					client.Close()
					if tunnel != nil {
						go tunnel.Close()
					}
				}
				return
			}
			if err != nil {
				log.Printf("connecting to %s: %v", m.Name, err)
				h.state, h.err = connFailed, err.Error()
				if a.switching == id {
					a.switching = ""
				}
				if a.current == id {
					a.err = "Could not reconnect to " + m.Name + ": " + err.Error()
				}
				a.invalidate()
				return
			}
			h.client, h.hello, h.tunnel, h.state, h.err = client, hello, tunnel, connReady, ""
			go a.watchHost(h)
			a.startWatch(h)
			if a.switching == id {
				a.switching = ""
				a.showMachine(h)
			}
			a.invalidate()
		})
	}()
	a.invalidate()
}

// disconnectMachine releases Desktop's connection while the remote sessions run on.
func (a *App) disconnectMachine(id string) {
	h := a.hosts[id]
	if id == localMachine || !h.ready() || a.quitting {
		return
	}
	if id == a.current {
		local := a.hosts[localMachine]
		if !local.ready() {
			a.hostOpen = false
			a.hostClosed()
			a.err = "Reconnect to " + thisMachine() + " before disconnecting from " + h.m.Name + "."
			a.invalidate()
			return
		}
		a.switching = ""
		a.showMachine(local)
		a.hostClosed()
	} else if a.hostOpen {
		a.hostFocus = true
	}
	h.state = connDisconnecting
	h.client.Close()
	a.syncTray()
	a.invalidate()
	go func() {
		if h.tunnel != nil {
			h.tunnel.Close()
		}
		a.onMain(func() {
			if a.hosts[id] != h {
				return
			}
			a.hosts[id] = &hostConn{m: h.m, state: connDisconnected}
			a.syncTray()
			a.invalidate()
		})
	}()
}

// watchHost marks a machine's connection lost when it ends.
func (a *App) watchHost(h *hostConn) {
	<-h.client.Closed()
	a.onMain(func() {
		if a.hosts[h.m.ID] != h || h.state != connReady || a.quitting {
			return
		}
		h.state, h.err = connLost, "Lost the connection."
		reason := ""
		if h.tunnel != nil {
			if msg := lastErrLine(h.tunnel.Err()); msg != "" {
				h.err = "Lost the connection: " + msg
				reason = " (" + msg + ")"
			}
		}
		// Shown, the machine gives the window back to this computer, with
		// a way back once it can be reached again.
		if a.current == h.m.ID && a.showLocalMachine() {
			a.err = "Lost the connection to " + h.m.Name + reason + ". Reconnect to get its panes back."
		}
		a.invalidate()
	})
}

// reconnect connects again to the machine the window shows, after its
// connection was lost, and restores its tabs.
func (a *App) reconnect() {
	a.err = ""
	id := a.current
	if a.lost != "" {
		id, a.lost = a.lost, ""
	}
	a.switchMachine(id)
}

// lastErrLine is the last line ssh wrote on its error output.
func lastErrLine(s string) string {
	s = strings.TrimSpace(s)
	return s[strings.LastIndexByte(s, '\n')+1:]
}

// leaveRemote is showLocalMachine, set at init: removeTab, which the
// command table reaches, cannot name it without an initialization cycle.
var leaveRemote func(*App) bool

func init() { leaveRemote = (*App).showLocalMachine }

// showLocalMachine puts the window back on this computer from another
// machine, which becomes a.lost, and reports whether it could.
func (a *App) showLocalMachine() bool {
	local := a.hosts[localMachine]
	if !a.isRemote() || local == nil || local.state != connReady || a.quitting {
		return false
	}
	from := a.current
	a.showMachine(local)
	a.lost = from
	return true
}

// sessionEnded closes the pane of a session whose output ended. On another
// machine the output also ends when the connection to it drops, its
// session perhaps running on: the pane then stays, kept in that machine's
// layout for a reconnect, while watchHost puts the window back here.
func (a *App) sessionEnded(p *Pane) {
	client := a.client
	if !a.isRemote() || client == nil {
		a.closePane(p, closeExit)
		return
	}
	go func() {
		var err error
		select {
		case <-client.Closed():
			err = errors.New("connection closed")
		default:
			_, err = client.List()
		}
		a.onMain(func() {
			if err != nil || p.closed || a.quitting || a.client != client {
				return
			}
			a.closePane(p, closeExit)
		})
	}()
}

// showMachine puts the window on h's machine: the layout of the one shown
// is saved and its panes let go of, their programs running on, and h's
// server's layout restored.
func (a *App) showMachine(h *hostConn) {
	if a.client != nil {
		if old := a.hosts[a.current]; old != nil && old.state == connReady {
			a.saveNow()
			a.endAllClosed()
		}
		a.detachPanes()
	}
	if a.pollStop != nil {
		close(a.pollStop)
		a.pollStop = nil
	}
	a.client, a.hello, a.current, a.lost = h.client, h.hello, h.m.ID, ""
	remoteHome = ""
	if h.m.remote() {
		remoteHome = h.hello.Host.Home
	}
	a.err = ""
	a.reset()
	if !a.restore() {
		a.newTab(homeDir())
	}
	a.handOff(h)
	a.jumpPending()
	a.changed()
	if a.win != nil {
		a.startPoll(a.win, h.client)
	}
	a.invalidate()
}

// closeHosts lets go of every machine's connection as the window closes;
// the sessions run on.
func (a *App) closeHosts() {
	for _, h := range a.hosts {
		if h.client != nil {
			h.client.Close()
		}
		if h.tunnel != nil {
			go h.tunnel.Close()
		}
	}
	a.hosts, a.current, a.switching, remoteHome = nil, "", "", ""
}

func (a *App) invalidate() {
	if a.win != nil {
		a.win.Update(a.bump)
	}
}
