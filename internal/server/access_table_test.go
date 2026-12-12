package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/kumoSleeping/iridium/internal/api"
	"github.com/kumoSleeping/iridium/internal/config"
	"github.com/kumoSleeping/iridium/internal/ident"
	"github.com/kumoSleeping/iridium/internal/irhelp"
	serverlink "github.com/kumoSleeping/iridium/internal/link"
	"github.com/kumoSleeping/iridium/internal/remote"
	"github.com/kumoSleeping/iridium/internal/satori"
	"github.com/kumoSleeping/iridium/internal/webapp"
)

// Who may do what (docs/api.md "身份"), every route and Satori method by every kind of caller:
// H the host's socket, T a login of this node not a guest, B a guest in channel A (not B), A an
// agent in a turn B started, P an app (its login) named in A, C a computer's own TOKEN, L a login
// of another Iridium's app whose link shares A's folder group (docs/link.md "重新设计"; a person's
// login acts there as one not a guest does, within what the link shares). A row
// says who gets past (its letters); one not there is refused (401, 403) or does not find what
// it asks for (404, or 422 of a session, user or guild it does not see). Where a route names a
// channel ({id}, $CH), the callers a guest ask of A, then of B, which none of them gets; the
// those not guests of a third, C, so that what they change is not A or B.
//
// The routes are irhelp's (TestAPICoversRoutes holds it to the server's) and the passkeys': one
// with no row fails, so that a route added later is thought of here. A row is one line.

type accessRow struct {
	who  string // H T B A P C: who gets past
	body string // the body ($CH the channel, $WORK the work folder, $HOST this one's host, $KUMO the person not a guest, by its whole ID, $BOT the app P is of, as a member); "" {}
	// skip: the callers let past are not called (it would update Iridium, reach the network,
	// end the test's own way in); the others are.
	skip bool
	// own: of its caller's own (a passkey, a login): {login} is the caller's for each.
	own bool
	// nf: a 404 is the route's own (no such avatar, role, face…), past the guards: ok.
	nf bool
	// id: what an app's {id} is ($KUMO a login there; $PEER the linked Iridium; else none there).
	id string
	// agents: of a channel's route, guests that may also ask of an agent of A (its
	// whole session id), never of B's; they ask of both.
	agents string
}

var accessTable = map[string]accessRow{
	// Satori.
	"POST channel.create":         {who: "HT", body: `{"_data":{"cwd":"$WORK"}}`}, // a guest: in a folder group given to it alone (TestGuestMakesChannelInGroup)
	"POST channel.list":           {who: "HTBAPL"},
	"POST channel.get":            {who: "HTBAPL", body: `{"channel_id":"$CH"}`},
	"POST channel.update":         {who: "HTBAL", body: `{"channel_id":"$CH","data":{"name":"x"}}`}, // a guest's agent: one it is in; one of a non-guest's turn any it sees (TestAgentManagesWhatItSees)
	"POST channel.delete":         {who: "HTL", body: `{"channel_id":"$DEL"}`},                      // a guest: where none but guests are (A has the host: TestGuestArchivesItsChannel)
	"POST guild.list":             {who: "HTBAPL"},
	"POST guild.get":              {who: "HTBAPL", body: `{"guild_id":"loose"}`},
	"POST guild.member.list":      {who: "HTBAPL", body: `{"_data":{"channel_id":"$CH"}}`},
	"POST guild.member.get":       {who: "HTBA", body: `{"user_id":"$KUMO","_data":{"channel_id":"$CH"}}`}, // an app: its own app's logins; the host is a login of this node
	"POST message.list":           {who: "HTBAPL", body: `{"channel_id":"$CH"}`},
	"POST message.get":            {who: "HTBAPL", body: `{"channel_id":"$CH","message_id":"1"}`},
	"POST message.update":         {who: "HTBAPL", body: `{"channel_id":"$CH","message_id":"999","content":"x"}`},
	"POST message.delete":         {who: "HTBAPL", body: `{"channel_id":"$CH","message_id":"999"}`},
	"POST message.create":         {who: "HTBAPL", body: `{"channel_id":"$CH","content":"hi"}`},
	"POST reaction.create":        {who: "HTBAPL", body: `{"channel_id":"$CH","message_id":"1","emoji":"x"}`},
	"POST reaction.delete":        {who: "HTBAPL", body: `{"channel_id":"$CH","message_id":"1","emoji":"x"}`},
	"POST reaction.list":          {who: "HTBAPL", body: `{"channel_id":"$CH","message_id":"1","emoji":"x"}`},
	"POST reaction.clear":         {who: "HTBAPL", body: `{"channel_id":"$CH","message_id":"1"}`},
	"POST meta":                   {who: "HTBAPL"},
	"POST login.get":              {who: "HTBAPL"},
	"POST user.get":               {who: "HTBAPL", body: `{"user_id":"$KUMO"}`},
	"POST upload.create":          {who: "HTBAPL", body: "multipart"},
	"POST internal/block.list":    {who: "HTAL", body: `{"channel_id":"$AGENT"}`}, // another Iridium's login: an agent of a channel shared with it (its work line, docs/link.md "谁")
	"POST internal/block.get":     {who: "HTAL", body: `{"channel_id":"$AGENT","message_id":"1"}`},
	"POST internal/block.outline": {who: "HTAL", body: `{"channel_id":"$AGENT"}`},
	"POST internal/button":        {who: "HTL", body: `{"id":"ask:$AGENT:nosuch","option":"allow"}`},

	// Channels.
	"GET internal/channels/{id}/members":             {who: "HTBAPL"},
	"POST internal/channels/{id}/members":            {who: "HTBAL", body: `{"agent":"claude"}`},    // a guest: a new agent in the channel's folder (TestGuestAddsAndRemovesAgent)
	"PATCH internal/channels/{id}/members/{member}":  {who: "HTBAL", body: `{"nick":"renamed"}`},    // a guest: an agent's
	"DELETE internal/channels/{id}/members/{member}": {who: "HTBAL"},                                // none there: a 422 of its own
	"POST internal/channels/{id}/archived/{member}":  {who: "HTBL"},                                 // none archived: a 422 of its own; an agent's ir brings none back
	"PUT internal/channels/{id}/people":              {who: "HTL", body: `{"people":["*","$BOT"]}`}, // another Iridium's person in a channel its link shares: one not a guest (rule one); A's people kept (P is among them)
	"GET internal/link/sessions":                     {who: "L"},                                    // another Iridium's own TOKEN only
	"GET internal/link/peer":                         {who: "L"},                                    // another Iridium's own TOKEN only
	"GET internal/channels/{id}/avatar":              {who: "HTBAPL", nf: true, agents: "BAPL"},     // an agent of A: its face
	"PUT internal/channels/{id}/avatar":              {who: "HTBAL"},
	"DELETE internal/channels/{id}/avatar":           {who: "HTBAL"},
	"GET internal/channels/{id}/reads":               {who: "HTBAPL"},
	"POST internal/channels/{id}/read":               {who: "HTBPL", body: `{"seq":1}`},
	"POST internal/channels/{id}/continue":           {who: "HTBPL", body: `{"seq":1}`},
	"GET internal/ats":                               {who: "HTBAPL"},
	"GET internal/unread":                            {who: "HTBAPL"},
	"GET internal/side":                              {who: "HTBAPL"},
	"POST internal/reads":                            {who: "HTBPL"},
	"GET internal/channels/{id}/profile":             {who: "HTBAPL"},
	"PATCH internal/channels/{id}":                   {who: "HTBAL", body: `{"intro":"x"}`},
	"GET internal/channels/{id}/scripts":             {who: "HTBAL"},
	"POST internal/channels/{id}/scripts":            {who: "HT", body: `{"name":"","run":""}`},
	"PATCH internal/channels/{id}/scripts/{name}":    {who: "HT"},
	"DELETE internal/channels/{id}/scripts/{name}":   {who: "HT"},
	"GET internal/channels/{id}/scripts/{name}/runs": {who: "HTBAL"},
	"POST internal/channels/{id}/scripts/{name}/run": {who: "HT"},
	"GET internal/agents/managed":                    {who: "HTB"},
	"POST internal/agents/archive":                   {who: "HTB"},
	"GET internal/agents/{agent}/choices":            {who: "HTBAL"},
	"GET internal/agents":                            {who: "HTBAPL"},
	"GET internal/members/{who}":                     {who: "HTBAPL"},
	"PATCH internal/members/{who}":                   {who: "HTAL", body: `{"intro":"x"}`}, // an agent: itself; another Iridium's person: an agent of a channel shared with it
	"GET internal/self":                              {who: "HTBAPL"},
	"PATCH internal/self":                            {who: "HTBAPL", body: `{"intro":"x"}`},
	"POST internal/recall":                           {who: "HTBAPL", body: `{"q":"x"}`},
	"POST internal/remember":                         {who: "HTBAPL", body: `{"text":"x"}`}, // an agent's alone: the rest a 400 of its own
	"GET internal/memory":                            {who: "HTA"},
	"DELETE internal/memory/{id}":                    {who: "HTA", nf: true},
	"GET internal/favorites":                         {who: "HTBAPL"},
	"PUT internal/favorites":                         {who: "HTBAPL", body: `{"channels":[]}`},
	"PATCH internal/favorites":                       {who: "HTBAPL", body: `{}`},
	"GET internal/roles":                             {who: "HTBAL"},
	"POST internal/roles":                            {who: "HT"},
	"PATCH internal/roles/{id}":                      {who: "HT", nf: true},
	"DELETE internal/roles/{id}":                     {who: "HT", nf: true},
	"GET internal/roles/{id}/avatar":                 {who: "HTBAPL", nf: true},
	"GET internal/personas":                          {who: "HTBAL"},
	"POST internal/guilds":                           {who: "HT", skip: true}, // not there without folder discovery (tests): TestCreateGuild
	"PATCH internal/guilds/{id}":                     {who: "HT", skip: true}, // not there without folder discovery (tests): manages() refuses the rest
	"PUT internal/guilds/order":                      {who: "HT", skip: true}, // not there without folder discovery (tests): manages() refuses the rest
	"GET internal/guilds/{id}/voice":                 {who: "HT", skip: true}, // no folder group here to see
	"GET internal/guilds/{id}/voice/members":         {who: "HT", skip: true},

	// Sessions, by a channel's id: a guest reads the channel it enters and adds a file.
	"GET internal/sessions":                           {who: "HTBAPL"},
	"GET internal/sessions/{id}":                      {who: "HTBAPL", agents: "BAL"}, // an agent of A: what a guest sees of it (guestView); another Iridium all of it (nonGuestAt)
	"GET internal/sessions/{id}/first":                {who: "HTBAPL", agents: "AL"},  // another Iridium's: an agent of a channel shared with it as one not a guest (nonGuestAt)
	"GET internal/sessions/{id}/image":                {who: "HTBAPL", agents: "AL"},
	"GET internal/sessions/{id}/commands":             {who: "HTBAPL", agents: "AL"},
	"GET internal/sessions/{id}/injections":           {who: "HTBAL", agents: "BAL"},
	"POST internal/sessions/{id}/confirm":             {who: ""},
	"GET internal/approvals":                          {who: "HTB"},
	"GET internal/sessions/{id}/presets":              {who: "HTBAL", agents: "BAL"},
	"GET internal/sessions/{id}/rules":                {who: "HT", agents: "L"},
	"DELETE internal/sessions/{id}/rules":             {who: "HT", agents: "L"},
	"PATCH internal/sessions/{id}":                    {who: "HT", agents: "BAL"}, // a channel's is channel.update; a guest, an agent's name alone (TestGuestAgentSettings)
	"POST internal/sessions/{id}/interrupt":           {who: "HT", agents: "BAL"},
	"POST internal/sessions/{id}/tasks/{task}/stop":   {who: "HTBAL", skip: true}, // the agent's own 500 for a task not there
	"POST internal/sessions/{id}/stop":                {who: "HTBAL", skip: true}, // stops C's agent: the next one's 500, no process
	"POST internal/sessions/{id}/recheck":             {who: "HTL", agents: "L"},  // a guest: looked at again within a minute anyway
	"PUT internal/sessions/{id}/model":                {who: "HT", body: `{"model":"x"}`, agents: "BAL"},
	"PUT internal/sessions/{id}/mode":                 {who: "HT", body: `{"mode":"x"}`, agents: "BAL"}, // of a channel, no such session: its agents'; a guest none that asks nobody (TestGuestAgentSettings)
	"PUT internal/sessions/{id}/effort":               {who: "HT", body: `{"effort":"x"}`, agents: "BAL"},
	"PUT internal/sessions/{id}/ultracode":            {who: "HT", agents: "BAL"},
	"PUT internal/sessions/{id}/preset":               {who: "HT", agents: "BAL"},
	"PUT internal/sessions/{id}/attach/{place}":       {who: ""}, // an app's alone, and every app is a guest (sessionRoute): no one
	"DELETE internal/sessions/{id}/attach/{place}":    {who: ""},
	"POST internal/sessions/{id}/queue/{input}/steer": {who: "HT", agents: "BAL"},
	"POST internal/sessions/{id}/continue":            {who: "HT", agents: "BAL"},
	"POST internal/sessions/{id}/shell":               {who: "HTL", body: `{"line":"true"}`, agents: "L"},
	"GET internal/sessions/{id}/files/{ref}":          {who: "HTBAPL", agents: "AL"},
	"GET internal/sessions/{id}/files/{ref}/thumb":    {who: "HTBAPL", agents: "AL"},
	"GET internal/sessions/{id}/files/{ref}/info":     {who: "HTBAPL", agents: "AL"},
	"POST internal/sessions/{id}/uploads":             {who: "HTBAPL", agents: "L", body: `{"name":"a.txt","size":1}`},
	"POST internal/sessions/{id}/attach":              {who: "H", body: `{"path":"$HOST:/nonexistent"}`},
	"PUT internal/uploads/{upload}":                   {who: "HTBAPL"},
	"GET internal/uploads/{upload}":                   {who: "HTBAPL"},
	"POST internal/uploads/{upload}/complete":         {who: "HTBAPL"},
	"DELETE internal/uploads/{upload}":                {who: "HTBAPL"},

	// Files, command lines, computers.
	"POST internal/links":            {who: "HA", body: `{"path":"$HOST:/nonexistent"}`},
	"GET internal/files":             {who: "H"},
	"GET internal/files/stat":        {who: ""}, // another Iridium's agent's ir alone (TestFarAgentCallersFiles)
	"GET internal/files/read":        {who: ""},
	"PUT internal/files/write":       {who: ""},
	"POST internal/files/mkdir":      {who: ""},
	"POST internal/files/copy":       {who: "HA", body: `{"from":"/nonexistent","to":"/nonexistent2"}`},
	"GET internal/web/files":         {who: "T"},
	"GET internal/web/files/content": {who: "T"},
	"GET internal/folders":           {who: "HT"},
	"POST internal/folders":          {who: "HT", body: `{"path":"$WORK","name":"made"}`},
	"GET internal/shell/{run}":       {who: "HTL"},
	// Terminals: of a computer's, who may run command lines there (terms_test.go); one not there
	// is a 422 of its own, to those who may have terminals at all.
	"GET internal/terms":                          {who: "HTBAL"},
	"POST internal/terms":                         {who: "HTL", skip: true}, // it would open a shell
	"POST internal/terms/run":                     {who: "HTL", body: `{"computer":"$HOST","line":"true"}`},
	"GET internal/terms/{id}":                     {who: "HTBAL"},
	"GET internal/terms/{id}/screen":              {who: "HTBAL"},
	"POST internal/terms/{id}/input":              {who: "HTBAL"},
	"POST internal/terms/{id}/pin":                {who: "HTBAL"},
	"DELETE internal/terms/{id}":                  {who: "HTBAL"},
	"GET internal/terms/{id}/ws":                  {who: "HTBAL"},
	"DELETE internal/shell/{run}":                 {who: "HTL"},
	"PUT internal/computers/local/{agent}/config": {who: "HT"},
	"POST internal/computers/{id}/grant":          {who: "HT"},
	"POST internal/computers/code":                {who: "HTB"},
	"GET internal/joined":                         {who: "HT"},
	"POST internal/joined":                        {who: "HT", body: `{"address":"https://other.example.com"}`},
	"DELETE internal/joined/{host}":               {who: "HT"},
	"GET internal/external/sessions":              {who: "HT", skip: true},
	"POST internal/external/adopt":                {who: "HT"},
	"POST internal/cli":                           {who: ""},
	"GET internal/exec":                           {who: "C"}, // an executor: an app's own TOKEN
	"PUT internal/exec/name":                      {who: "C", body: `{"name":"pc"}`},

	// Credentials, GitHub.
	"GET internal/secrets":                             {who: "HT"},
	"PUT internal/secrets/{name}":                      {who: "HTA", body: `{"note":"x"}`},
	"DELETE internal/secrets/{name}":                   {who: "H"},
	"POST internal/secrets/use":                        {who: "HA", body: `{"names":["NOSUCH"],"command":"x"}`},
	"GET internal/github":                              {who: "HTBAPL"},
	"PUT internal/github":                              {who: "HTB"},
	"POST internal/github/device":                      {who: "HTB", skip: true},
	"POST internal/github/device/{id}":                 {who: "HTB", nf: true},
	"DELETE internal/github":                           {who: "HTB"},
	"DELETE internal/github/{member}":                  {who: "HT"},
	"GET internal/github/token":                        {who: "HA"},
	"GET internal/github/pull/{owner}/{repo}/{number}": {who: "HTB", skip: true},

	// Apps, logins, needs.
	"GET internal/me":                                 {who: "HTBAPL"},
	"POST internal/local/login":                       {who: "H", body: `{"login":"nobody"}`}, // this machine's own way in, in person
	"GET internal/local/login":                        {who: "H"},
	"DELETE internal/local/login":                     {who: "H", skip: true}, // it would log the socket out
	"PUT internal/me/profile":                         {who: "HTBAPL", body: `{"name":""}`},
	"PUT internal/me/device":                          {who: "HTBAPL", body: `{"device":"phone"}`}, // an app: a 422 of its own
	"PUT internal/apps/{id}/profile":                  {who: "HT", body: `{"name":""}`, id: "$KUMO"},
	"PUT internal/apps/{id}/device":                   {who: "HT", body: `{"device":"phone"}`, id: "$KUMO"},
	"PUT internal/apps/{id}/users":                    {who: "HT", body: `{"users":[]}`},
	"PUT internal/apps/{id}/owner":                    {who: "HT", body: `{"clear":true}`},
	"PUT internal/apps/{id}/sync":                     {who: "HT", body: `{"on":false}`, id: "$PEER"}, // 同步更新: a person not a guest; the other Iridium itself (its TOKEN) is no caller here
	"PUT internal/apps/{app}/logins/{login}/guest":    {who: "HT", body: `{"guest":false}`},
	"POST internal/apps":                              {who: "HTA", body: `{"name":""}`}, // an agent: a need
	"POST internal/apps/{id}/token":                   {who: "HTA"},
	"DELETE internal/apps/{id}":                       {who: "HT"},
	"DELETE internal/apps/{id}/logins/{login}":        {who: "HT"},
	"GET internal/apps/{id}/logins/{login}/avatar":    {who: "HTBAPL", nf: true},
	"PUT internal/apps/{id}/logins/{login}/avatar":    {who: "HT"},
	"DELETE internal/apps/{id}/logins/{login}/avatar": {who: "HT"},
	"PUT internal/me/logins/{login}/avatar":           {who: "PL"},
	"PUT internal/me/logins/{login}/profile":          {who: "PL"},
	"POST internal/pair/back":                         {who: "L"},
	"GET internal/apps":                               {who: "HTBAPL"},
	"GET internal/nodes":                              {who: "HTBAPL"},
	"GET internal/usage":                              {who: "HTBAPL"},
	"GET internal/home":                               {who: "HTBAPL"},
	"POST internal/quota/refresh":                     {who: "HT", body: `{"agent":"pi"}`},
	"POST internal/usage/reassign":                    {who: "HT", body: `{"from":["gone"],"to":"$KUMO"}`},
	"GET internal/quota":                              {who: "HT"},
	"GET internal/sessions/{id}/quota":                {who: "HTBAL", nf: true, agents: "BAL"},
	"POST internal/invites":                           {who: "HT"}, // a new login; {login} its own: every login in person (TestIssueOwnLink)
	"GET internal/needs":                              {who: "HTBPL"},
	"GET internal/needs/{id}":                         {who: "HTA"},
	"POST internal/needs/{id}":                        {who: "HT", body: `{"allow":false}`},
	"POST internal/pair":                              {who: "HTBAPL", body: `{"name":""}`}, // always open (kumo, 2026-12-02): past the guards, a bad name
	"GET internal/pair/{request}":                     {who: "HTBAPL"},
	"GET internal/settings":                           {who: "HT"},
	"PUT internal/settings":                           {who: "HT", skip: true},
	"GET internal/public":                             {who: "HT"},
	"PUT internal/public":                             {who: "H", skip: true},
	"DELETE internal/public":                          {who: "HT"}, // a person in person; no flow here: 409 past the guard
	"POST internal/public/flow":                       {who: "HT", body: `{"method":"url","url":"https://x.example"}`},
	"POST internal/public/flow/answer":                {who: "HT", body: `{"host":"x"}`},
	"POST internal/public/flow/retry":                 {who: "HT"},
	"POST internal/public/tunnel":                     {who: "H"}, // the host's own ir; no tunnel here: 409
	"POST internal/public/local":                      {who: "H"}, // this machine's cookie: the socket in person, never over the network
	"GET internal/serverlinks":                        {who: "HT"},
	"POST internal/serverlinks":                       {who: "HT"}, // a person in person: past the guard, a 400 for no url
	"DELETE internal/serverlinks/{id}":                {who: "HT"}, // a 422 of its own: none there
	"POST internal/serverlinks/{id}/pair":             {who: "HT"}, // a 422 of its own: none there
	"PATCH internal/serverlinks/{id}":                 {who: "HT"}, // a 422 of its own: none there
	"GET internal/update":                             {who: "HTBAPL"},
	"GET internal/changelog":                          {who: "HTBAPL"},
	"POST internal/update/check":                      {who: "HT", skip: true},
	"POST internal/update":                            {who: "HT", skip: true},
	"POST internal/link/update":                       {body: `{"version":"v1.2.3"}`}, // even L names a login; the bare Link token is tested by TestSyncUpdateNotice
	"GET internal/face":                               {who: "HTBAPL", nf: true},
	"GET internal/nodes/{node}/avatar":                {who: "HTL", nf: true}, // no such node: a 422 of its own; another Iridium's person too: a face of a node this one links, its + of a channel here lists it (rule one)
	"PUT internal/face":                               {who: "HT"},
	"DELETE internal/face":                            {who: "HT"},

	// The passkeys (not in irhelp): one's own, or a non-guest's (the host's too); bound by
	// the login itself in person, not a guest or allowed to (the guest here is not).
	"GET internal/apps/{app}/logins/{login}/passkeys":                  {who: "HTB", own: true},
	"POST internal/apps/{app}/logins/{login}/passkeys/options":         {who: "TB", own: true},
	"POST internal/apps/{app}/logins/{login}/passkeys":                 {who: "TB", own: true, body: `{"flow":"nosuch","response":{}}`},
	"PUT internal/apps/{app}/logins/{login}/passkeys/{passkey}/device": {who: "HTB", own: true, body: `{"device":""}`},
	"DELETE internal/apps/{app}/logins/{login}/passkeys/{passkey}":     {who: "HTB", own: true},

	// A login's devices and authenticator (docs/web.md "设备"): its own, or a non-guest's;
	// bound by itself (as the passkeys); renewal unlocked by one not a guest.
	"GET internal/apps/{app}/logins/{login}/devices":                  {who: "HTB", own: true},
	"DELETE internal/apps/{app}/logins/{login}/devices/{device}":      {who: "HTB", own: true}, // no such device: a 422 of its own
	"POST internal/apps/{app}/logins/{login}/devices/{device}/unlock": {who: "HT", own: true},
	"POST internal/apps/{app}/logins/{login}/authenticator":           {who: "TB", own: true},
	"PUT internal/apps/{app}/logins/{login}/authenticator":            {who: "TB", own: true, body: `{"code":"000000"}`},
	"DELETE internal/apps/{app}/logins/{login}/authenticator":         {who: "HTB", own: true},
}

// passkeyRoutes are the passkeys' routes, built from a base in routes_passkeys.go (irhelp has
// them not).
var passkeyRoutes = []string{
	"GET internal/apps/{app}/logins/{login}/passkeys",
	"POST internal/apps/{app}/logins/{login}/passkeys/options",
	"POST internal/apps/{app}/logins/{login}/passkeys",
	"PUT internal/apps/{app}/logins/{login}/passkeys/{passkey}/device",
	"DELETE internal/apps/{app}/logins/{login}/passkeys/{passkey}",
}

// accessWorld is the test's Iridium: the channels, who calls, how.
type accessWorld struct {
	l                   *live
	a, b, c             string // channels: A (B's), B (a guest's), C (the non-guest callers')
	helperA, helperB    string // an agent of A, of B
	helperA2            string // another agent of A: what A, the guest's agent, asks of
	helperC, otherAgent string
	delH, delT, delL    string // channels the non-guest callers archive (channel.delete); delL in the group shared
	kumo, guest         string // a login not a guest, the guest
	bot, pc, peer       api.Token
	webTok              string
	meta                map[string]http.Header
	// groupA, groupB: with folders, the folder groups A (and its agent) and B (and its) are in.
	groupA, groupB int64
}

func newAccessWorld(t *testing.T) *accessWorld { return newAccessWorldAs(t, false) }

// newAccessWorldAs is the world, the guest given A by itself (as before folder groups), or
// with folders given A's folder group, A and its agent in it, B and its in another, and A's people
// not naming it (it speaks there as given the group: worked out, not written in).
func newAccessWorldAs(t *testing.T, folders bool) *accessWorld {
	return newAccessWorldWith(t, folders, nil)
}

// newAccessWorldWith is newAccessWorldAs, ready run on the server before it serves.
func newAccessWorldWith(t *testing.T, folders bool, ready func(*Server, config.Config)) *accessWorld {
	l := startWith(t, func(s *Server, cfg config.Config, _ string) {
		s.Remote = &remote.Hub{}
		s.WatchMachines()
		if ready != nil {
			ready(s, cfg)
		}
	})
	w := &accessWorld{l: l, meta: map[string]http.Header{}}
	own := func() (string, string) {
		ch := l.create(200, "socket", api.NewSession{Cwd: atHost(l.work)})
		var ms api.ChannelMembers
		l.want(200, "socket", "POST", "/v1/internal/channels/"+ch+"/members", api.NewMember{Agent: api.AgentClaude}, &ms)
		agent := ""
		for _, m := range ms.Members {
			if m.Session != "" {
				agent = m.Session
			}
		}
		if agent == "" {
			t.Fatalf("no agent in %s: %+v", ch, ms)
		}
		return ch, agent
	}
	w.a, w.helperA = own()
	var ms api.ChannelMembers
	l.want(200, "socket", "POST", "/v1/internal/channels/"+w.a+"/members", api.NewMember{Agent: api.AgentClaude, Nick: "second"}, &ms)
	for _, m := range ms.Members {
		if m.Session != "" && m.Session != w.helperA {
			w.helperA2 = m.Session
		}
	}
	w.b, w.helperB = own()
	w.c, w.helperC = own()
	w.delH = l.create(200, "socket", api.NewSession{Cwd: atHost(l.work)})
	w.delT = l.create(200, "socket", api.NewSession{Cwd: atHost(l.work)})
	w.delL = l.create(200, "socket", api.NewSession{Cwd: atHost(l.work)})
	w.otherAgent = l.create(200, "socket", api.NewSession{Agent: api.AgentClaude, Cwd: atHost(l.work), Text: "alone"})
	l.waitReply("socket", w.otherAgent, "ok: alone")
	w.bot = l.newApp("bot")
	now := time.Now()
	l.s.st.AddLogin(w.bot.App.ID, "main", "main", 20, now)
	l.s.st.ApproveLogin(w.bot.App.ID, "main", now)
	w.pc = l.newApp("pc")
	if err := l.s.st.SetMachine(w.pc.App.ID, []byte(`{}`)); err != nil {
		t.Fatal(err)
	}
	if _, err := l.s.gate().SetType(w.pc.App.ID, api.TypeComputer); err != nil {
		t.Fatal(err)
	}
	l.want(200, "socket", "PUT", "/v1/internal/channels/"+w.a+"/people", api.People{People: []string{w.l.s.self + "/*", w.l.s.appMember(w.bot.App.ID)}}, nil)
	l.want(200, "socket", "PUT", "/v1/internal/public", api.SetPublic{Origin: "https://ir.example.com"}, nil)
	w.kumo = l.addPanel("kumo")
	info, err := l.s.gate().CreateWebLogin("guest")
	if err != nil {
		t.Fatal(err)
	}
	l.s.joined(webapp.Joined{Endpoint: info})
	w.guest = info.ID
	if folders {
		for _, g := range []struct {
			at       *int64
			path     string
			sessions []string
		}{{&w.groupA, l.work + "/ga", []string{w.a, w.helperA, w.helperA2}}, {&w.groupB, l.work + "/gb", []string{w.b, w.helperB}}} {
			id, err := l.s.st.CreateWorkspace(filepath.Base(g.path), g.path)
			if err != nil {
				t.Fatal(err)
			}
			*g.at = id
			for _, x := range g.sessions {
				if err := l.s.st.Assign(x, id, true); err != nil {
					t.Fatal(err)
				}
			}
		}
		l.want(200, "socket", "PUT", "/v1/internal/channels/"+w.a+"/people", api.People{People: []string{w.l.s.personID(w.kumo), w.l.s.appMember(w.bot.App.ID)}}, nil)
		var cs api.GuestState
		l.want(200, "socket", "PUT", "/v1/internal/apps/"+w.l.s.self+"/logins/"+w.guest+"/guest", api.SetGuest{Guest: true, Guilds: []int64{w.groupA}}, &cs)
		if len(cs.Guilds) != 1 || len(cs.Channels) != 0 {
			t.Fatalf("its folder groups: %+v", cs)
		}
	} else {
		// A given by itself, as a channel was before folder groups were given (kumo, 2026-12-02).
		cs, err := l.s.setGuest(w.guest, true, nil, []string{w.a}, true)
		if err != nil || len(cs.Channels) != 1 {
			t.Fatalf("its channels: %+v %v", cs, err)
		}
	}
	w.webTok = l.s.webToken
	// Another Iridium linked here, its link sharing A's folder group (a group of A alone where the
	// guest has none); its login "mio" made as it first speaks, approved at once.
	shared := w.groupA
	if !folders {
		g, err := l.s.st.CreateWorkspace("linked", l.work+"/linked")
		if err != nil {
			t.Fatal(err)
		}
		if err := l.s.st.Assign(w.a, g, true); err != nil {
			t.Fatal(err)
		}
		shared = g
	}
	if err := l.s.st.Assign(w.delL, shared, true); err != nil {
		t.Fatal(err)
	}
	peer, tok, err := l.s.gate().CreateApp("east", linkAppType)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.s.links.Add(serverlink.Link{ID: "peerlink", Name: "east", URL: "http://127.0.0.1:1", Token: "x", App: peer.ID, Groups: []int64{shared}}); err != nil {
		t.Fatal(err)
	}
	w.peer = api.Token{App: l.s.appOf(peer), Token: tok}
	// The agent of A works for the guest.
	l.s.noteOrigin(caller{Identity: l.s.webWho(w.guest, "guest")}, w.helperA, "")
	return w
}

// caller letters, in the table's order.
const accessCallers = "HTBAPCL"

// do sends method path (an /v1/ path) with body as caller k; the status and the body.
func (w *accessWorld) do(k byte, method, path string, body []byte, ctype string) (int, string) {
	l := w.l
	var req *http.Request
	client := l.web
	switch k {
	case 'H', 'A':
		client = l.sock
		req, _ = http.NewRequest(method, "http://ir"+path, bytes.NewReader(body))
		if k == 'A' {
			req.Header.Set(HeaderAgent, "1")
			req.Header.Set(HeaderSession, w.helperA)
		}
	default:
		req, _ = http.NewRequest(method, l.base+path, bytes.NewReader(body))
		switch k {
		case 'T', 'B':
			req.Header.Set("Authorization", "Bearer "+w.webTok)
			login := w.kumo
			if k == 'B' {
				login = w.guest
			}
			req.Header.Set(HeaderLogin, login)
			req.Header.Set(satori.HeaderPlatform, w.l.s.self)
		case 'P':
			req.Header.Set("Authorization", "Bearer "+w.bot.Token)
			req.Header.Set(HeaderLogin, "main")
			req.Header.Set(satori.HeaderPlatform, w.bot.App.ID)
		case 'C':
			req.Header.Set("Authorization", "Bearer "+w.pc.Token)
		case 'L':
			req.Header.Set("Authorization", "Bearer "+w.peer.Token)
			req.Header.Set(HeaderLogin, "mio")
			req.Header.Set(satori.HeaderPlatform, w.peer.App.ID)
		}
	}
	if k == 'H' || k == 'A' {
		if strings.HasPrefix(path, "/v1/") && (!strings.HasPrefix(path, "/v1/internal/") || strings.HasPrefix(path, "/v1/internal/block.") || path == "/v1/internal/button") {
			h := w.metaOf(k)
			for key, v := range h {
				req.Header[key] = v
			}
		}
	}
	if body != nil {
		req.Header.Set("Content-Type", orOf(ctype, "application/json"))
	}
	resp, err := client.Do(req)
	if err != nil {
		l.t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(raw)
}

func orOf(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// metaOf is the Satori headers caller k (on the socket) speaks with: its meta's first login.
func (w *accessWorld) metaOf(k byte) http.Header {
	key := string(k)
	if h, ok := w.meta[key]; ok {
		return h
	}
	as := "socket"
	if k == 'A' {
		as = "agent-in:" + w.helperA
	}
	var m satori.Meta
	w.l.do(as, "POST", "/v1/meta", map[string]any{}, &m)
	h := http.Header{}
	if len(m.Logins) > 0 && m.Logins[0].User != nil {
		h.Set(satori.HeaderPlatform, m.Logins[0].Platform)
		h.Set(satori.HeaderUser, m.Logins[0].User.ID)
	}
	w.meta[key] = h
	return h
}

// outcome is how a call went: "ok" (past the guards), "no" (refused or not found). nf: a 404 is
// the route's own.
func outcome(code int, body string, nf bool) string {
	switch {
	case code == 404 && nf:
		return "ok"
	case code == 401 || code == 403 || code == 404:
		return "no"
	case code == 422:
		var e api.Error
		json.Unmarshal([]byte(body), &e)
		if slices.Contains([]string{"no_such_session", "no_such_user", "no_such_guild"}, e.Code) {
			return "no"
		}
	}
	return "ok"
}

var pathParam = regexp.MustCompile(`\{[a-z]+\}`)

// target is what a call is of: id, a session's ({id} of sessions/…), ch a channel's ({id} of
// channels/…, $CH), agent an agent's session ($AGENT, a member); name says it in a failure.
type target struct {
	id, ch, agent, name string
	agentOK             bool // an agent of A asked of, for the row's agents
}

// targets are what caller k asks of for row r of route p: those not guests C (its agent's session
// for a session's route); the rest A, which a row may let it through, then B, and for a
// session's route A's agent (another's session than its own), which they never get.
func (w *accessWorld) targets(k byte, p string, r accessRow) []target {
	session := strings.HasPrefix(p, "internal/sessions/{id}")
	if strings.Contains("HT", string(k)) {
		t := target{id: w.c, ch: w.c, agent: w.helperC, name: "C"}
		if session {
			t.id = w.helperC
		}
		return []target{t}
	}
	out := []target{{id: w.a, ch: w.a, agent: w.helperA, name: "A"}}
	if strings.Contains(p, "{id}") && (session || strings.HasPrefix(p, "internal/channels/")) || strings.Contains(r.body, "$CH") || strings.Contains(r.body, "$AGENT") || r.body == "multipart" {
		out = append(out, target{id: w.b, ch: w.b, agent: w.helperB, name: "B"})
		if session && k != 'A' && r.agents == "" {
			out = append(out, target{id: w.helperA, ch: w.a, agent: w.helperA, name: "A's agent"})
		}
	}
	if r.agents != "" {
		// Of a session's route, A asks of A's other agent: the first is its own session.
		agent := w.helperA
		if session && k == 'A' {
			agent = w.helperA2
		}
		out = append(out, target{id: agent, ch: w.a, agent: agent, name: "A's agent", agentOK: strings.IndexByte(r.agents, k) >= 0})
		out = append(out, target{id: w.helperB, ch: w.b, agent: w.helperB, name: "B's agent"})
	}
	return out
}

// fill is route path p (internal/…) with its parameters for caller k asking of t.
func (w *accessWorld) fill(k byte, method, p string, t target, r accessRow) string {
	return pathParam.ReplaceAllStringFunc(p, func(param string) string {
		switch param {
		case "{id}":
			switch {
			case strings.HasPrefix(p, "internal/sessions/"), strings.HasPrefix(p, "internal/channels/"):
				return t.id
			case strings.HasPrefix(p, "internal/guilds/"):
				return "1"
			case strings.HasPrefix(p, "internal/memory/"):
				return "0"
			case strings.HasPrefix(p, "internal/apps/") && r.id == "$KUMO":
				return w.kumo
			case r.id == "$PEER":
				return w.peer.App.ID
			}
			return "nosuch"
		case "{member}":
			if strings.HasPrefix(p, "internal/github/") {
				return "local"
			}
			if strings.Contains("HT", string(k)) && method != "PATCH" || method == "DELETE" {
				return ident.AgentOf(w.l.s.self, "nobody") // not to take C's agent, or A's, out
			}
			return ident.AgentOf(w.l.s.self, t.agent)
		case "{who}":
			return ident.AgentOf(w.l.s.self, t.agent)
		case "{app}":
			return w.l.s.self
		case "{login}":
			if r.own && k == 'B' {
				return w.guest
			}
			return w.kumo
		case "{agent}":
			return "claude"
		case "{name}":
			return "NOSUCH"
		case "{place}":
			return "claude.ultracode"
		}
		return "nosuch"
	})
}

// body is row r's body for caller k asking of t; its content type.
func (w *accessWorld) body(k byte, r accessRow, t target) ([]byte, string) {
	if r.body == "multipart" {
		var b bytes.Buffer
		mw := multipart.NewWriter(&b)
		mw.WriteField("channel_id", t.ch)
		f, _ := mw.CreateFormFile("file", "a.txt")
		f.Write([]byte("a"))
		mw.Close()
		return b.Bytes(), mw.FormDataContentType()
	}
	del := t.ch
	switch k {
	case 'H':
		del = w.delH
	case 'T':
		del = w.delT
	case 'L':
		del = w.delL
	}
	s := strings.NewReplacer("$CH", t.ch, "$WORK", atHost(w.l.work), "$HOST", atRef(""), "$KUMO", w.l.s.personID(w.kumo), "$AGENT", t.agent, "$OTHER", w.otherAgent, "$DEL", del, "$BOT", w.l.s.appMember(w.bot.App.ID)).Replace(orOf(r.body, "{}"))
	return []byte(s), ""
}

// routesOf are the routes the table must have: irhelp's and the passkeys'.
func routesOf() []string {
	var out []string
	for _, r := range irhelp.Routes() {
		out = append(out, r.Method+" "+r.Path)
	}
	return append(out, passkeyRoutes...)
}

// The same table, the guest given A's folder group (kumo, 2026-12-02), not A by itself:
// what is outside it (B, in another group; A's agent, in the group but an agent's own session)
// refused everywhere as before; A, whose people do not name it, entered and spoken in.
func TestAccessTableFolders(t *testing.T) {
	t.Parallel()
	accessTableOf(t, newAccessWorldAs(t, true))
}

func accessTableOf(t *testing.T, w *accessWorld) {
	routes := routesOf()
	for _, k := range routes {
		if _, ok := accessTable[k]; !ok {
			t.Errorf("%s: no row in accessTable (who may call it?)", k)
		}
	}
	for k := range accessTable {
		if !slices.Contains(routes, k) {
			t.Errorf("%s: a row for no route", k)
		}
	}
	print := os.Getenv("TRUST_TABLE") != ""
	var lines []string
	counts := map[string]int{}
	cells := 0
	for _, route := range routes {
		r, ok := accessTable[route]
		if !ok {
			continue
		}
		method, p, _ := strings.Cut(route, " ")
		var got []string
		for i := range len(accessCallers) {
			k := accessCallers[i]
			allowed := strings.IndexByte(r.who, k) >= 0
			if allowed && r.skip {
				got = append(got, string(k)+"=skip")
				continue
			}
			for j, tg := range w.targets(k, p, r) {
				path := "/v1/" + p
				if strings.HasPrefix(p, "internal/") {
					path = "/v1/" + w.fill(k, method, p, tg, r)
				}
				body, ctype := w.body(k, r, tg)
				if method == "GET" || method == "HEAD" {
					body = nil
					switch {
					case strings.HasPrefix(p, "internal/web/files"):
						path += "?path=" + url.QueryEscape(atHost(w.l.work))
					case p == "internal/folders":
						path += "?path=" + url.QueryEscape(atHost(""))
					}
				}
				code, raw := w.do(k, method, path, body, ctype)
				o := outcome(code, raw, r.nf)
				want := "no"
				if allowed && j == 0 || tg.agentOK {
					want = "ok"
				}
				cells++
				counts[fmt.Sprintf("%c %s", k, o)]++
				if code >= 500 {
					t.Errorf("%s by %c of %s: %d %s", route, k, tg.name, code, raw)
				}
				got = append(got, fmt.Sprintf("%c:%s=%d:%s", k, tg.name, code, o))
				if o != want && !print {
					t.Errorf("%s by %c of %s: %d (%s), want %s: %.200s", route, k, tg.name, code, o, want, raw)
				}
			}
		}
		lines = append(lines, route+"  "+strings.Join(got, " "))
	}
	if print {
		sort.Strings(lines)
		t.Log("\n" + strings.Join(lines, "\n"))
	}
	t.Logf("%d routes, %d calls: %v", len(routes), cells, counts)
}
