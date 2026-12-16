package gameservice

import (
	"2019_1_OPG_plus_2/internal/pkg/monitoring"
	"fmt"
	"sync"
	"time"
)

// I have both mutex and chan because Hub is the most stressed component of all system
// The mutex+chan setup has shown the best RPS result, so I stopped here
type Hub struct {
	rooms    map[string]*Room
	attacher chan *Room
	service  *Service
	mutex    *sync.RWMutex
}

func NewHub(service *Service) *Hub {
	return &Hub{
		attacher: make(chan *Room, 1024),
		rooms:    make(map[string]*Room),
		service:  service,
		mutex:    &sync.RWMutex{},
	}
}

func (h *Hub) AttachRooms(rooms ...*Room) error {
	for _, room := range rooms {
		if h.getRoom(room.id) != nil {
			h.service.Log.LogErr("ROOM %q EXISTS", room.id)
			return fmt.Errorf("ROOM %q EXISTS", room.id)
		}
		h.attacher <- room
	}
	return nil
}

func (h *Hub) Run() {
	ticker := time.NewTicker(time.Second * 20)
	defer ticker.Stop()
	for _, room := range h.rooms {
		go room.Run()
	}

	for {
		select {
		case room := <-h.attacher:
			h.service.Log.LogTrace("CREATING ROOM %q", room.id)
			h.mutex.Lock()
			h.rooms[room.id] = room
			h.mutex.Unlock()
			go room.Run()
		case <-ticker.C:
			conns, rooms := h.countActive()
			h.service.Log.LogInfo("HUB INFO: conns: %d, rooms : %d", conns, rooms)
			monitoring.ActiveConns.Set(float64(conns))
			monitoring.ActiveRooms.Set(float64(rooms))
		}
	}
}

func (h *Hub) countActive() (conns int, rooms int) {
	h.mutex.RLock()
	defer h.mutex.RUnlock()
	for _, room := range h.rooms {
		conns += int(room.connsNum.Load())
	}
	return conns, len(h.rooms)
}

func (h *Hub) getRoom(id string) *Room {
	h.mutex.RLock()
	defer h.mutex.RUnlock()
	return h.rooms[id]
}

func (h *Hub) detachRoom(room *Room) {
	h.mutex.Lock()
	defer h.mutex.Unlock()
	if h.rooms[room.id] == room {
		delete(h.rooms, room.id)
	}
}
