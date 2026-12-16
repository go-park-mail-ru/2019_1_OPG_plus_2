package gameservice

import (
	"2019_1_OPG_plus_2/internal/pkg/db"
	"encoding/json"
	"fmt"
	"sync/atomic"
	"time"

	"2019_1_OPG_plus_2/internal/pkg/models"
	"2019_1_OPG_plus_2/internal/pkg/tsLogger"
)

var (
	timeToKillRoom = 1 * time.Minute
	timeToReturn   = 15 * time.Second
)

type Message struct {
	msg      []byte
	feedback *Client
}

type Room struct {
	gameModel *GameModel
	id        string
	hub       *Hub
	clients   map[*Client]bool
	connsNum  atomic.Int32
	timer     *time.Timer

	// The channels are unbuffered to keep the order of events of one client.
	messageHandler chan Message
	register       chan *Client
	unregister     chan *Client
	returnExpired  chan *Client

	// The last connections of the players who are not here during the game.
	absent map[string]*Client

	closeRequest chan struct{}
	done         chan struct{}

	maxPlayersNum     int
	currentPlayersNum int
	finished          bool
}

func newRoom(hub *Hub, id string) *Room {
	r := &Room{
		hub:            hub,
		id:             id,
		messageHandler: make(chan Message),
		register:       make(chan *Client),
		unregister:     make(chan *Client),
		returnExpired:  make(chan *Client),
		absent:         make(map[string]*Client),
		closeRequest:   make(chan struct{}, 1),
		done:           make(chan struct{}),
		clients:        make(map[*Client]bool),
		maxPlayersNum:  2,
		timer:          time.NewTimer(timeToKillRoom),
	}
	r.gameModel = NewGameModel(r)
	return r
}

func (r *Room) Run() {
	defer r.shutdown()
	for !r.finished {
		select {
		case client := <-r.register:
			r.hub.service.Log.LogTrace("Room %v: client connected: %v", r.id, client.conn.RemoteAddr())
			r.resetTimer()
			r.clients[client] = true
			r.connsNum.Add(1)
		case client := <-r.unregister:
			r.hub.service.Log.LogTrace("Room %v: client disconnected: %v", r.id, client.username)
			r.resetTimer()
			r.disconnect(client)
		case client := <-r.returnExpired:
			if r.absent[client.username] == client {
				r.forfeit(client.username)
			}
		case message := <-r.messageHandler:
			r.resetTimer()
			if !r.clients[message.feedback] {
				continue
			}
			m, err := r.handleMessage(message)
			if err != nil {
				r.send(message.feedback, NewBroadcastErrorMessage(err.Error()))
			} else if m != nil {
				r.broadcastMsg(m)
			}
		case <-r.timer.C:
			r.hub.service.Log.LogTrace("Room %v: timer fired", r.id)
			r.handleIdle()
		case <-r.closeRequest:
			r.finished = true
		}
		if m, err := r.CheckReady(); err == nil {
			r.broadcastMsg(m)
		}
	}
}

func (r *Room) Close() {
	select {
	case r.closeRequest <- struct{}{}:
	default:
	}
}

func (r *Room) shutdown() {
	r.hub.service.Log.LogTrace("Room %v: close", r.id)
	r.timer.Stop()
	r.hub.detachRoom(r)
	for client := range r.clients {
		r.send(client, NewBroadcastEventMessage("room_close", fmt.Sprintf("room %q closes", r.id)))
		r.drop(client)
	}
	close(r.done)
}

func (r *Room) resetTimer() {
	if !r.timer.Stop() {
		select {
		case <-r.timer.C:
		default:
		}
	}
	r.timer.Reset(timeToKillRoom)
}

func (r *Room) handleIdle() {
	switch {
	case r.gameModel.IsRunning():
		r.forfeit(r.gameModel.players[r.gameModel.whoseTurn].Username)
	case len(r.clients) > 0:
		r.resetTimer()
	default:
		r.finished = true
	}
}

func (r *Room) drop(client *Client) {
	delete(r.clients, client)
	close(client.send)
	r.connsNum.Add(-1)
}

func (r *Room) disconnect(client *Client) {
	if !r.clients[client] {
		return
	}
	r.drop(client)
	switch {
	case !client.registered:
	case !r.gameModel.IsRunning():
		r.gameModel.RemovePlayer(client.username)
		r.currentPlayersNum = len(r.gameModel.players)
	case client.left:
		r.forfeit(client.username)
	default:
		r.absent[client.username] = client
		time.AfterFunc(timeToReturn, func() {
			select {
			case r.returnExpired <- client:
			case <-r.done:
			}
		})
	}
}

func (r *Room) forfeit(username string) {
	players := r.gameModel.players
	winner, loser := players[0], players[1]
	if winner.Username == username {
		winner, loser = loser, winner
	}
	r.finish(winner, loser)
}

func (r *Room) finish(winner models.RoomPlayer, loser models.RoomPlayer) {
	inc, dec := db.DefaultScoreInc, db.DefaultScoreDec
	err := db.UpdateScoresAndWinRate(winner.Username, loser.Username, inc, dec)
	if err != nil {
		r.hub.service.Log.LogErr("Room %v: database err: %v", r.id, err)
		inc, dec = 0, 0
	}
	m, _ := json.Marshal(NewBroadcastEventMessage("win", map[string]interface{}{
		"winner":    winner,
		"score_inc": inc,
		"score_dec": -dec,
	}))
	r.broadcastMsg(m)
	r.finished = true
}

func (r *Room) send(client *Client, message interface{}) {
	data, err := json.Marshal(message)
	if err != nil {
		r.hub.service.Log.LogErr("Room %v: %v", r.id, err)
		return
	}
	r.sendRaw(client, data)
}

func (r *Room) sendRaw(client *Client, message []byte) {
	select {
	case client.send <- message:
	default:
		// The client doesn't read: readPump fails on the closed connection and unregisters it.
		_ = client.conn.Close()
	}
}

func (r *Room) broadcastMsg(message []byte) {
	for client := range r.clients {
		if client.registered {
			r.sendRaw(client, message)
		}
	}
}

func (r *Room) handleMessage(message Message) ([]byte, error) {
	var msg GenericMessage
	err := json.Unmarshal(message.msg, &msg)
	tsLogger.LogInfo("ROOM %q: %+v", r.id, msg)
	if err != nil {
		return nil, fmt.Errorf("JSON parsing: " + err.Error())
	}

	if msg.User == "SERVICE" {
		return nil, fmt.Errorf("using SERVICE username is illegal))")
	}

	switch msg.MType {
	case "game":
		message.msg, err = r.performGameLogic(message)
		return message.msg, err

	case "chat":
		message.msg, err = r.performChatLogic(message)
		return message.msg, err

	case "register":
		message.msg, err = r.performRegisterLogic(message)
		return message.msg, err

	default:
		return nil, fmt.Errorf("message type invalid")
	}
}

func (r *Room) performGameLogic(message Message) ([]byte, error) {
	r.hub.service.Log.LogTrace("Room %v: perform game logic", r.id)
	if !r.gameModel.IsReady() {
		return nil, fmt.Errorf("room not ready yet")
	}
	msg := message.msg
	var gameAction GameMessage
	err := json.Unmarshal(message.msg, &gameAction)
	if err != nil {
		return nil, err
	}
	if gameAction.User != message.feedback.username {
		return nil, fmt.Errorf("you are not %q", gameAction.User)
	}
	if gameAction.User != r.gameModel.players[r.gameModel.whoseTurn].Username {
		return nil, fmt.Errorf("it's not your turn")
	}

	err = r.gameModel.DoTurn(gameAction)
	if err != nil {
		return nil, err
	}
	if r.gameModel.Check() {
		// The turn has passed to the winner: the one who colors the last cell loses.
		players := r.gameModel.players
		r.finish(players[r.gameModel.whoseTurn], players[(r.gameModel.whoseTurn+1)%len(players)])
		return nil, nil
	}

	return msg, nil
}

func (r *Room) performChatLogic(message Message) ([]byte, error) {
	var chatMessage ChatMessage
	err := json.Unmarshal(message.msg, &chatMessage)

	if err != nil {
		return nil, err
	}

	return message.msg, nil

}

func (r *Room) performRegisterLogic(message Message) ([]byte, error) {
	r.hub.service.Log.LogTrace("Room %v: perform register logic", r.id)
	client := message.feedback
	if client.registered {
		return nil, fmt.Errorf("already registered")
	}
	var registerMessage RegisterMessage
	err := json.Unmarshal(message.msg, &registerMessage)
	if err != nil {
		return nil, err
	}

	isReturned := r.gameModel.HasPlayer(registerMessage.User)
	if !isReturned && len(r.gameModel.players) >= r.maxPlayersNum {
		return nil, fmt.Errorf("room is full")
	}

	client.username = registerMessage.User
	client.avatar = registerMessage.Avatar
	client.registered = true

	if isReturned {
		delete(r.absent, client.username)
		r.replaceClients(client)
		if r.gameModel.IsRunning() {
			// Only the returned player needs it: the others are already in the game.
			r.sendRaw(client, message.msg)
			r.send(client, r.readyMessage())
			return nil, nil
		}
		return message.msg, nil
	}

	r.gameModel.players = append(r.gameModel.players, models.RoomPlayer{
		Username: registerMessage.User,
		Avatar:   registerMessage.Avatar,
	})
	r.currentPlayersNum = len(r.gameModel.players)
	if len(r.gameModel.players) == r.maxPlayersNum {
		r.gameModel.ready = true
	}

	return message.msg, nil
}

// A player has one connection, the latest.
func (r *Room) replaceClients(current *Client) {
	for client := range r.clients {
		if client != current && client.registered && client.username == current.username {
			r.send(client, NewBroadcastEventMessage("replaced", "the game is open in another tab"))
			r.drop(client)
		}
	}
}

func (r *Room) readyMessage() *BroadcastEventMessage {
	return NewBroadcastEventMessage("ready", map[string]interface{}{
		"field":       r.gameModel.GetField(),
		"locked":      r.gameModel.GetLocked(),
		"players_num": r.currentPlayersNum,
		"players":     r.gameModel.players,
		"whose_turn":  r.gameModel.players[r.gameModel.whoseTurn].Username,
	})
}

func (r *Room) CheckReady() ([]byte, error) {
	if r.gameModel.IsRunning() {
		return nil, fmt.Errorf("game is running")
	}
	if r.gameModel.IsReady() {
		r.hub.service.Log.LogTrace("Room %v: ready", r.id)
		r.gameModel.Init()
		r.gameModel.running = true
		m, _ := json.Marshal(r.readyMessage())
		return m, nil
	}
	return nil, fmt.Errorf("not ready yet")
}
