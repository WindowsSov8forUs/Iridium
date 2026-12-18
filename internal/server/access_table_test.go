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
	"github.com/kumoSleeping/iridium/internal/place"
	"github.com/kumoSleeping/iridium/internal/remote"
	"github.com/kumoSleeping/iridium/internal/satori"
	"github.com/kumoSleeping/iridium/internal/session"
	"github.com/kumoSleeping/iridium/internal/store"
	"github.com/kumoSleeping/iridium/internal/webapp"
)

// Each irhelp route and passkey route has one row. Letters in who pass its
// access check. The handler can still reject a missing resource or bad body.
// H local entry, M host Master, S admin (merged with Bash), G user[guilds] (guild A),
// N an unlisted login, A an agent acting for G, P a Bot named in A,
// C a Computer TOKEN, L Link admin, K Link user[guilds] (guild A), R return access
// through a peer agent present in A. B is outside guild A's grant.
//
// TestAPICoversRoutes compares irhelp to the server. TestAccessRouteCoverage checks
// the table against that same inventory, including the passkey routes.
const (
	hostCallers   = "HMSGNAPC"
	linkCallers   = "LK"
	returnCaller  = "R"
	accessCallers = hostCallers + linkCallers + returnCaller
)

type accessRow struct {
	who  string
	body string // the body ($CH the channel, $WORK the work folder, $HOST this one's host, $KUMO the person not a guest, by its whole ID, $BOT the app P is of, as a member); "" {}
	// skip: the callers let past are not called (it would update Iridium, reach the network,
	// end the test's own way in); the others are.
	skip bool
	// own: of its caller's own (a passkey, a login): {login} is the caller's for each.
	own bool
	// nf: a 404 is the route's own (no such avatar, role, face…), past the guards: ok.
	nf bool
	// id: what an app's {id} is ($KUMO a login there; $PEER the linked Iridium; $PC an unowned Computer).
	id string
	// agents: of a channel's route, guests that may also ask of an agent of A (its
	// whole session id), never of B's; they ask of both.
	agents string
}

var accessTable = map[string]accessRow{
	// Satori.
	"POST channel.create":         {who: "HMS", body: `{"_data":{"cwd":"$WORK"}}`}, // The requested folder is outside G’s grant.
	"POST channel.list":           {who: "HMSGNAPLKR"},
	"POST channel.get":            {who: "HMSGAPLKR", body: `{"channel_id":"$CH"}`},
	"POST channel.update":         {who: "HMSGALK", body: `{"channel_id":"$CH","data":{"name":"x"}}`}, // A acts in its own channel.
	"POST channel.delete":         {who: "HMSL", body: `{"channel_id":"$DEL"}`},                       // A includes the host.
	"POST guild.list":             {who: "HMSGNAPLKR"},
	"POST guild.get":              {who: "HMSGNAPLKR", body: `{"guild_id":"loose"}`},
	"POST guild.member.list":      {who: "HMSGAPLKR", body: `{"_data":{"channel_id":"$CH"}}`},
	"POST guild.member.get":       {who: "HMSGA", body: `{"user_id":"$KUMO","_data":{"channel_id":"$CH"}}`}, // an app: its own app's logins; the host is a login of this node
	"POST message.list":           {who: "HMSGAPLKR", body: `{"channel_id":"$CH"}`},
	"POST message.get":            {who: "HMSGAPLKR", body: `{"channel_id":"$CH","message_id":"1"}`},
	"POST message.update":         {who: "HMSGAPLKR", body: `{"channel_id":"$CH","message_id":"999","content":"x"}`},
	"POST message.delete":         {who: "HMSGAPLKR", body: `{"channel_id":"$CH","message_id":"999"}`},
	"POST message.create":         {who: "HMSGAPLKR", body: `{"channel_id":"$CH","content":"$TEXT"}`},
	"POST reaction.create":        {who: "HMSGAPLKR", body: `{"channel_id":"$CH","message_id":"1","emoji":"x"}`},
	"POST reaction.delete":        {who: "HMSGAPLKR", body: `{"channel_id":"$CH","message_id":"1","emoji":"x"}`},
	"POST reaction.list":          {who: "HMSGAPLKR", body: `{"channel_id":"$CH","message_id":"1","emoji":"x"}`},
	"POST reaction.clear":         {who: "HMSGAPLKR", body: `{"channel_id":"$CH","message_id":"1"}`},
	"POST meta":                   {who: "HMSGNAPLKR"},
	"POST login.get":              {who: "HMSGNAPLKR"},
	"POST user.get":               {who: "HMSGAPLKR", body: `{"user_id":"$KUMO"}`},
	"POST upload.create":          {who: "HMSGAPLKR", body: "multipart"},
	"POST internal/block.list":    {who: "HMSAL", body: `{"channel_id":"$AGENT"}`}, // another Iridium's login: an agent of a channel shared with it (its work line, docs/link.md "谁")
	"POST internal/block.get":     {who: "HMSAL", body: `{"channel_id":"$AGENT","message_id":"1"}`},
	"POST internal/block.outline": {who: "HMSAL", body: `{"channel_id":"$AGENT"}`},
	"POST internal/button":        {who: "HMSL", body: `{"id":"ask:$AGENT:nosuch","option":"allow"}`},

	// Channels.
	"GET internal/channels/{id}/members":             {who: "HMSGAPLKR"},
	"POST internal/channels/{id}/members":            {who: "HMSGALK", body: `{"agent":"claude"}`},  // a guest: a new agent in the channel's folder (TestGuestAddsAndRemovesAgent)
	"PATCH internal/channels/{id}/members/{member}":  {who: "HMSGALK", body: `{"nick":"renamed"}`},  // a guest: an agent's
	"DELETE internal/channels/{id}/members/{member}": {who: "HMSGALK"},                              // none there: a 422 of its own
	"POST internal/channels/{id}/archived/{member}":  {who: "HMSGLK"},                               // none archived: a 422 of its own; an agent's ir brings none back
	"PUT internal/channels/{id}/people":              {who: "HMSL", body: `{"people":["*","$BOT"]}`}, // The Bot stays in A.
	"GET internal/link/confirm":                      {who: "HMSGN"},
	"POST internal/link/confirm":                     {who: "HMSGN"},
	"GET internal/link/access":                       {},
	"GET internal/link/github":                       {},                                              // bare Link token, single-hop lookup
	"POST internal/link/binds":                       {who: "LKR"},              // another Iridium's own: of its logins
	"POST internal/binds":                            {who: "HMSGN"},           // a person of this node
	"DELETE internal/binds":                          {who: "HMSGN", nf: true}, // no pair: 404
	"PUT internal/binds/looks":                       {who: "HMSGN", nf: true}, // no pair: 404
	"GET internal/channels/{id}/viewers":             {who: "LKR"},
	"POST internal/link/continuation":                {},                                              // a bare Link token, tested by TestContinuationReturnsToChannelHost
	"GET internal/link/sessions":                     {who: "LKR"},                                    // another Iridium's own TOKEN only
	"GET internal/link/peer":                         {who: "LKR"},                                    // another Iridium's own TOKEN only
	"GET internal/channels/{id}/avatar":              {who: "HMSGAPLKR", nf: true, agents: "GAPLK"}, // an agent of A: its face
	"PUT internal/channels/{id}/avatar":              {who: "HMSGALK"},
	"DELETE internal/channels/{id}/avatar":           {who: "HMSGALK"},
	"GET internal/channels/{id}/reads":               {who: "HMSGAPLKR"},
	"POST internal/channels/{id}/read":               {who: "HMSGPLKR", body: `{"seq":1}`},
	"POST internal/channels/{id}/continue":           {who: "HMSGPLK", body: `{"seq":1}`},
	"GET internal/ats":                               {who: "HMSGNAPLKR"},
	"GET internal/unread":                            {who: "HMSGNAPLKR"},
	"GET internal/side":                              {who: "HMSGNAPLKR"},
	"POST internal/reads":                            {who: "HMSGNPLKR"},
	"GET internal/channels/{id}/profile":             {who: "HMSGAPLKR"},
	"PATCH internal/channels/{id}":                   {who: "HMSGALK", body: `{"intro":"x"}`},
	"GET internal/actors":                            {who: "HMSL"},
	"GET internal/channels/{id}/scripts":             {who: "HMSGALK"},
	"POST internal/channels/{id}/scripts":            {who: "HMS", body: `{"name":"","run":""}`},
	"PATCH internal/channels/{id}/scripts/{name}":    {who: "HMS"},
	"DELETE internal/channels/{id}/scripts/{name}":   {who: "HMS"},
	"GET internal/channels/{id}/scripts/{name}/runs": {who: "HMSGALK"},
	"POST internal/channels/{id}/scripts/{name}/run": {who: "HMS"},
	"GET internal/agents/managed":                    {who: "HMSGNA"},
	"POST internal/agents/archive":                   {who: "HMSGNA"},
	"POST internal/channels/archive":                 {who: "HMS"},
	"GET internal/agents/{agent}/choices":            {who: "HMSGNALK"},
	"GET internal/agents/{agent}/avatar":             {who: "HMSGNALK", nf: true},
	"GET internal/agents":                            {who: "HMSGNAPLKR"},
	"GET internal/members/{who}":                     {who: "HMSGAPLKR"},
	"PATCH internal/members/{who}":                   {who: "HMSAL", body: `{"intro":"x"}`}, // an agent: itself; another Iridium's person: an agent of a channel shared with it
	"GET internal/self":                              {who: "HMSGNAPLKR"},
	"PATCH internal/self":                            {who: "HMSGNAPLKR", body: `{"intro":"x"}`},
	"POST internal/recall":                           {who: "HMSGNAPLKR", body: `{"q":"x"}`},
	"GET internal/favorites":                         {who: "HMSGNAPLKR"},
	"PUT internal/favorites":                         {who: "HMSGNAPLKR", body: `{"channels":[]}`},
	"PATCH internal/favorites":                       {who: "HMSGNAPLKR", body: `{}`},
	"GET internal/roles":                             {who: "HMSGNALK"},
	"POST internal/roles":                            {who: "HMSL"},
	"PATCH internal/roles/{id}":                      {who: "HMSL", nf: true},
	"DELETE internal/roles":                          {who: "HMS"},
	"DELETE internal/roles/{id}":                     {who: "HMSL", nf: true},
	"GET internal/roles/{id}/avatar":                 {who: "HMSGNAPLKR", nf: true},
	"GET internal/personas":                          {who: "HMSGNALK"},
	"POST internal/guilds":                           {who: "HMS", skip: true},  // not there without folder discovery (tests): TestCreateGuild
	"GET internal/guilds/{id}/avatar":                {who: "HMSGAPLK", skip: true}, // requires discovery; TestLogicalGuild
	"PUT internal/guilds/{id}/avatar":                {who: "HMS", skip: true},
	"DELETE internal/guilds/{id}/avatar":             {who: "HMS", skip: true},
	"DELETE internal/guilds/{id}":                    {who: "HMS", skip: true}, // TestLogicalGuild
	"PATCH internal/guilds/{id}":                     {who: "HMS", skip: true}, // not there without folder discovery (tests): manages() refuses the rest; Path stays bash-only
	"PUT internal/guilds/order":                      {who: "HMS", skip: true}, // not there without folder discovery (tests): manages() refuses the rest
	"GET internal/guilds/{id}/voice":                 {who: "HMS", skip: true},  // no folder group here to see
	"GET internal/guilds/{id}/voice/members":         {who: "HMS", skip: true},

	// Sessions, by a channel's id: a guest reads the channel it enters and adds a file.
	"GET internal/sessions":                           {who: "HMSGNAPLKR"},
	"GET internal/sessions/{id}":                      {who: "HMSGAPLKR", agents: "GALK"}, // an agent of A: what a guest sees of it (guestView); another Iridium all of it (nonGuestAt)
	"GET internal/sessions/{id}/first":                {who: "HMSGAPLKR", agents: "AL"},    // another Iridium's: an agent of a channel shared with it as one not a guest (nonGuestAt)
	"GET internal/sessions/{id}/image":                {who: "HMSGAPLKR", agents: "AL"},
	"GET internal/sessions/{id}/commands":             {who: "HMSGAPLKR", agents: "AL"},
	"GET internal/sessions/{id}/injections":           {who: "HMSGALK", agents: "GALK"},
	"POST internal/sessions/{id}/confirm":             {who: ""},
	"GET internal/approvals":                          {who: "HMSGN"},
	"GET internal/sessions/{id}/presets":              {who: "HMSGALK", agents: "GALK"},
	"GET internal/sessions/{id}/rules":                {who: "HMS", agents: "L"},
	"DELETE internal/sessions/{id}/rules":             {who: "HMS", agents: "L"},
	"PATCH internal/sessions/{id}":                    {who: "HMS", agents: "GALK"}, // G/D/K may rename a member, not its session.
	"POST internal/sessions/{id}/interrupt":           {who: "HMS", agents: "GALK"},
	"POST internal/sessions/{id}/tasks/{task}/stop":   {who: "HMSGALK", skip: true}, // Stopping a task changes it for later callers.
	"POST internal/sessions/{id}/stop":                {who: "HMSGALK", skip: true}, // Stopping C's agent leaves later callers no process.
	"DELETE internal/sessions/{id}/turn/permission":   {who: "HMSGLK", skip: true},  // In-person self-revoke only (A/P/C/N/R refused); revoking G's turn drops A's origin for later calls.
	"POST internal/sessions/{id}/recheck":             {who: "HMSL", agents: "L"},    // a guest: looked at again within a minute anyway
	"PUT internal/sessions/{id}/model":                {who: "HMS", body: `{"model":"x"}`, agents: "GALK"},
	"PUT internal/sessions/{id}/mode":                 {who: "HMS", body: `{"mode":"x"}`, agents: "GALK"}, // of a channel, no such session: its agents'; a guest none that asks nobody (TestGuestAgentSettings)
	"PUT internal/sessions/{id}/effort":               {who: "HMS", body: `{"effort":"x"}`, agents: "GALK"},
	"PUT internal/sessions/{id}/ultracode":            {who: "HMS", agents: "GALK"},
	"PUT internal/sessions/{id}/preset":               {who: "HMS", agents: "GALK"},
	"PUT internal/sessions/{id}/attach/{place}":       {who: ""}, // an app's alone, and every app is a guest (sessionRoute): no one
	"DELETE internal/sessions/{id}/attach/{place}":    {who: ""},
	"POST internal/sessions/{id}/queue/{input}/steer": {who: "HMS", agents: "GALK"},
	"POST internal/sessions/{id}/continue":            {who: "HMS", agents: "GALK"},
	"POST internal/sessions/{id}/shell":               {who: "HMSL", body: `{"line":"true"}`, agents: "L"},
	"GET internal/sessions/{id}/files/{ref}":          {who: "HMSGAPLKR", agents: "AL"},
	"GET internal/sessions/{id}/files/{ref}/thumb":    {who: "HMSGAPLKR", agents: "AL"},
	"GET internal/sessions/{id}/files/{ref}/info":     {who: "HMSGAPLKR", agents: "AL"},
	"POST internal/sessions/{id}/uploads":             {who: "HMSGAPLKR", agents: "L", body: `{"name":"a.txt","size":1}`},
	"POST internal/sessions/{id}/attach":              {who: "H", body: `{"path":"$HOST:/nonexistent"}`},
	"PUT internal/uploads/{upload}":                   {who: "HMSGNAPLKR"},
	"GET internal/uploads/{upload}":                   {who: "HMSGNAPLKR"},
	"POST internal/uploads/{upload}/complete":         {who: "HMSGNAPLKR"},
	"DELETE internal/uploads/{upload}":                {who: "HMSGNAPLKR"},

	// Files, command lines, computers.
	"POST internal/links":            {who: "HA", body: `{"path":"$HOST:/nonexistent"}`},
	"GET internal/files":             {who: "H"},
	"GET internal/files/stat":        {who: ""}, // another Iridium's agent's ir alone (TestFarAgentCallersFiles)
	"GET internal/files/read":        {who: ""},
	"PUT internal/files/write":       {who: ""},
	"POST internal/files/mkdir":      {who: ""},
	"PUT internal/files/commit":      {who: ""},
	"POST internal/files/tool":       {who: "", body: `{"path":"/@ir/$HOST/nonexistent"}`},
	"POST internal/files/copy":       {who: "HA", body: `{"from":"/nonexistent","to":"/nonexistent2"}`},
	"GET internal/web/files":         {who: "MS"},
	"GET internal/web/files/content": {who: "MS"},
	"GET internal/folders":           {who: "HMS"},
	"POST internal/folders":          {who: "HMS", body: `{"path":"$WORK","name":"made"}`},
	"GET internal/shell/{run}":       {who: "HMSL"},
	"GET internal/cu/cap":            {who: "HMSAL"},
	"GET internal/cu/hosts":          {who: "HMSAL"},
	"GET internal/cu/stream":         {who: "HMSL", skip: true}, // Long-lived binary stream; tested in routes_cu_test.go.
	"POST internal/cu/run":           {who: "HMSL"}, // Empty script reaches validation only with host Bash.
	"POST internal/sessions/inject-image": {who: "A", body: `{"images":[{"mimeType":"image/png","data":"iVBORw0KGgo="}]}`},
	// Terminals: of a computer's, who may run command lines there (terms_test.go); one not there
	// is a 422 of its own, to those who may have terminals at all.
	"GET internal/terms":                          {who: "HMSGNAL"},
	"POST internal/terms":                         {who: "HMSL", skip: true}, // it would open a shell
	"GET internal/bot-work":                       {who: "HMSP"},
	"POST internal/bot-work":                      {who: "HMS"},
	"POST internal/bot-work/{id}":                 {who: ""}, // No task granted in this table.
	"DELETE internal/bot-work/{id}":               {who: "HMS"},
	"POST internal/terms/run":                     {who: "HMSL", body: `{"computer":"$HOST","line":"true"}`},
	"GET internal/terms/{id}":                     {who: "HMSGNAL"},
	"GET internal/terms/{id}/screen":              {who: "HMSGNAL"},
	"POST internal/terms/{id}/input":              {who: "HMSGNAL"},
	"POST internal/terms/{id}/pin":                {who: "HMSGNAL"},
	"DELETE internal/terms/{id}":                  {who: "HMSGNAL"},
	"GET internal/terms/{id}/ws":                  {who: "HMSGNAL"},
	"DELETE internal/shell/{run}":                 {who: "HMSL"},
	"PUT internal/computers/local/{agent}/config": {who: "HMS"},
	"POST internal/computers/{id}/grant":          {id: "$PC"}, // Only its owner can approve a grant. This Computer has none.
	"POST internal/computers/code":                {who: "HMSGN"},
	"GET internal/joined":                         {who: "HMS"},
	"POST internal/joined":                        {who: "HMS", body: `{"address":"https://other.example.com"}`},
	"DELETE internal/joined/{host}":               {who: "HMS"},
	"GET internal/external/sessions":              {who: "HMS", skip: true},
	"POST internal/external/adopt":                {who: "HMS"},
	"POST internal/cli":                           {who: ""},
	"GET internal/exec":                           {who: "C"}, // an executor: an app's own TOKEN
	"PUT internal/exec/name":                      {who: "C", body: `{"name":"pc"}`},

	// Credentials, GitHub.
	"GET internal/secrets":                             {who: "HMSGNA"},                       // those its roster gives each: none here
	"PUT internal/secrets/{name}":                      {who: "HMSGNA", body: `{"note":"x"}`}, // a new name: any login in person (none valued here: 400 past the guard); A asks a person
	"DELETE internal/secrets/{name}":                   {who: "HMSGNA"},                       // a person or an agent of their turn; none by that name: 422 before its roster is asked
	"POST internal/secrets/use":                        {who: "HA", body: `{"names":["NOSUCH"],"command":"x"}`},
	"GET internal/github":                              {who: "HMSGNAPLKR"},
	"PUT internal/github":                              {who: "HMSGN"},
	"POST internal/github/device":                      {who: "HMSGN", skip: true},
	"POST internal/github/device/{id}":                 {who: "HMSGN", nf: true},
	"DELETE internal/github":                           {who: "HMSGN"},
	"DELETE internal/github/{member}":                  {who: "HMS"},
	"GET internal/github/token":                        {who: "HA"},
	"GET internal/github/pull/{owner}/{repo}/{number}": {who: "HMSGN", skip: true},

	// Apps, logins, needs.
	"GET internal/me":                {who: "HMSGNAPLKR"},
	"POST internal/me/welcome":       {who: "HMSGN"},
	"POST internal/local/login":      {who: "H", body: `{"login":"nobody"}`}, // this machine's own way in, in person
	"GET internal/local/login":       {who: "H"},
	"DELETE internal/local/login":    {who: "H", skip: true}, // it would log the socket out
	"PUT internal/me/profile":        {who: "HMSGNAPLKR", body: `{"name":""}`},
	"PUT internal/me/device":         {who: "HMSGNAPLKR", body: `{"device":"phone"}`}, // an app: a 422 of its own
	"PUT internal/apps/{id}/profile": {who: "HMS", body: `{"name":""}`, id: "$KUMO"},
	"PUT internal/apps/{id}/device":  {who: "HMS", body: `{"device":"phone"}`, id: "$KUMO"},

	"GET internal/machines/{m}/access":          {who: "HMSGA"},
	"PUT internal/machines/{m}/access/{who}":    {who: "HMS"},
	"DELETE internal/machines/{m}/access/{who}": {who: "HMS"},
	"PUT internal/machines/{m}/master":          {who: "H", body: `{"who":"$KUMO"}`},
	"PUT internal/apps/{id}/owner":              {who: "HMS", body: `{"clear":true}`},
	"PUT internal/apps/{id}/sync":               {who: "HMS", body: `{"on":false}`, id: "$PEER"}, // Sync updates follow POST internal/update (Admin[Bash]).

	"POST internal/apps":                                {who: "HMSA", body: `{"name":""}`}, // an agent: a need
	"POST internal/apps/{id}/token":                     {who: "HMSA"},
	"DELETE internal/apps/{id}":                         {who: "HMS"},
	"DELETE internal/apps/{id}/logins/{login}":          {who: "HMS"},
	"PUT internal/apps/{id}/managed-logins":             {who: "HMS", body: `{"on":true}`},
	"GET internal/apps/{id}/logins/{login}/avatar":      {who: "HMSGNAPLKR", nf: true},
	"PUT internal/apps/{id}/logins/{login}/avatar":      {who: "HMS"},
	"DELETE internal/apps/{id}/logins/{login}/avatar":   {who: "HMS"},
	"PUT internal/me/logins/{login}/avatar":             {who: "PLKR"},
	"PUT internal/me/logins/{login}/profile":            {who: "PLKR"},
	"POST internal/pair/back":                           {who: "LKR"},
	"GET internal/apps":                                 {who: "HMSGNAPLKR"},
	"GET internal/nodes":                                {who: "HMSGNAPLKR"},
	"GET internal/usage":                                {who: "HMSGNAPLKR"},
	"GET internal/home":                                 {who: "HMSGNAPLKR"},
	"POST internal/quota/refresh":                       {who: "HMS", body: `{"agent":"pi"}`},
	"POST internal/usage/reassign":                      {who: "HMS", body: `{"from":["gone"],"to":"$KUMO"}`},
	"GET internal/quota":                                {who: "HMS"},
	"GET internal/sessions/{id}/quota":                  {who: "HMSGALK", nf: true, agents: "GALK"},
	"POST internal/invites":                             {who: "HMS"}, // a new login; {login} its own: every login in person (TestIssueOwnLink)
	"GET internal/needs":                                {who: "HMSGNPLKR"},
	"GET internal/needs/{id}":                           {who: "HMSA"},
	"POST internal/needs/{id}":                          {who: "HMS", body: `{"allow":false}`},
	"POST internal/pair":                                {who: "HMSGNAPLKR", body: `{"name":""}`}, // always open (kumo, 2026-12-02): past the guards, a bad name
	"GET internal/pair/{request}":                       {who: "HMSGNAPLKR"},
	"GET internal/storage":                              {who: "HMS"},
	"POST internal/storage":                             {who: "HMS"},
	"GET internal/harness":                              {who: "HMS", skip: true},
	"POST internal/harness":                             {who: "HMS"},
	"GET internal/settings":                             {who: "HMS"},
	"PUT internal/settings":                             {who: "HMS", skip: true},
	"GET internal/utils/names":                          {who: "HMSL"},
	"POST internal/utils/names":                         {who: "HMSL", body: `{"names":["TestPoolName"]}`},
	"DELETE internal/utils/names":                       {who: "HMSL", body: `{"names":["TestPoolName"]}`},
	"GET internal/public":                               {who: "HMS"},                                                     // the host's Master and Admin[Bash], from anywhere
	"PUT internal/public":                               {who: "HMS", skip: true},                                         // as POST public/flow; off ("") as DELETE
	"DELETE internal/public":                            {who: "H"},                                                       // Admin[Bash], not through the public address (M and S come by it here); no flow here: 409 past the guard
	"POST internal/public/flow":                         {who: "HMS", body: `{"method":"url","url":"https://x.example"}`}, // no flow here: 409 past the guard
	"POST internal/public/flow/answer":                  {who: "HMS", body: `{"host":"x"}`},
	"POST internal/public/flow/retry":                   {who: "HMS"},
	"POST internal/public/tunnel":                       {who: "HMS"}, // no tunnel here: 409
	"POST internal/public/local":                        {who: "H"},   // this machine's cookie: the socket in person, never over the network
	"GET internal/serverlinks":                          {who: "HMS"},
	"POST internal/serverlinks":                         {who: "HMS"}, // a person with bash in person: past the guard, a 400 for no url
	"DELETE internal/serverlinks/{id}":                  {who: "HMS"}, // a 422 of its own: none there
	"POST internal/serverlinks/{id}/pair":               {who: "HMS"}, // a 422 of its own: none there
	"PATCH internal/serverlinks/{id}":                   {who: "HMS"}, // a 422 of its own: none there
	"GET internal/update":                               {who: "HMSGNAPLKR"},
	"GET internal/changelog":                            {who: "HMSGNAPLKR"},
	"POST internal/update/check":                        {who: "HMS", skip: true},
	"POST internal/update":                              {who: "HMS", skip: true},
	"POST internal/update/runtime":                      {who: "H", skip: true},         // Host socket without a login, covered by TestRuntimeUpdate.
	"POST internal/link/update":                         {body: `{"version":"v1.2.3"}`}, // L names a login; the bare Link token is tested by TestSyncUpdateNotice
	"GET internal/face":                                 {who: "HMSGNAPLKR", nf: true},
	"GET internal/nodes/{node}/avatar":                  {who: "HMSLKR", nf: true}, // no such node: a 422 of its own; another Iridium's person too: a face of a node this one links, its + of a channel here lists it (rule one)
	"POST internal/nodes/{node}/guilds/{guild}/decline": {who: "HMS", nf: true},    // no such node: a 422 of its own
	"PUT internal/face":                                 {who: "HMS"},
	"DELETE internal/face":                              {who: "HMS"},
	"PUT internal/name":                                 {who: "HMS", body: `{"name":"x"}`, skip: true}, // renames the node: the table's own name for it changed

	// Passkeys are bound by the login itself in person.
	"GET internal/apps/{app}/logins/{login}/passkeys":                  {who: "HMSGN", own: true},
	"POST internal/apps/{app}/logins/{login}/passkeys/link":            {who: "MSGN", own: true},
	"POST internal/apps/{app}/logins/{login}/passkeys/options":         {who: "MSGN", own: true},
	"POST internal/apps/{app}/logins/{login}/passkeys":                 {who: "MSGN", own: true, body: `{"flow":"nosuch","response":{}}`},
	"PUT internal/apps/{app}/logins/{login}/passkeys/{passkey}/device": {who: "HMSGN", own: true, body: `{"device":""}`},
	"DELETE internal/apps/{app}/logins/{login}/passkeys/{passkey}":     {who: "HMSGN", own: true},

	// A login manages its own devices. Unlocking a renewal requires an admin.
	"GET internal/apps/{app}/logins/{login}/devices":                  {who: "HMSGN", own: true},
	"DELETE internal/apps/{app}/logins/{login}/devices/{device}":      {who: "HMSGN", own: true}, // no such device: a 422 of its own
	"POST internal/apps/{app}/logins/{login}/devices/{device}/unlock": {who: "HMS", own: true},
	"POST internal/apps/{app}/logins/{login}/authenticator":           {who: "MSGN", own: true},
	"PUT internal/apps/{app}/logins/{login}/authenticator":            {who: "MSGN", own: true, body: `{"code":"000000"}`},
	"DELETE internal/apps/{app}/logins/{login}/authenticator":         {who: "HMSGN", own: true},
}

// passkeyRoutes are the passkeys' routes, built from a base in routes_passkeys.go (irhelp has
// them not).
var passkeyRoutes = []string{
	"GET internal/apps/{app}/logins/{login}/passkeys",
	"POST internal/apps/{app}/logins/{login}/passkeys/link",
	"POST internal/apps/{app}/logins/{login}/passkeys/options",
	"POST internal/apps/{app}/logins/{login}/passkeys",
	"PUT internal/apps/{app}/logins/{login}/passkeys/{passkey}/device",
	"DELETE internal/apps/{app}/logins/{login}/passkeys/{passkey}",
}

// accessWorld is the test's Iridium: the channels, who calls, how.
type accessWorld struct {
	l                   *live
	a, b, c             string // shared A, out-of-scope B, host callers' C
	helperA, helperB    string // an agent of A, of B
	helperA2            string // another agent of A: what A, the guest's agent, asks of
	helperC, otherAgent string
	delH, delT, delL    string
	delS, delK          string // separate channel.delete targets for S and K
	task                string // a live task of helperA2
	kumo, guest         string // a login not a guest, the guest
	bot, pc, peer, back api.Token
	local               map[byte]string // table logins by role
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
	if ok, err := l.s.st.AddApprovedLogin(w.bot.App.ID, "main", "main", now); err != nil || !ok {
		t.Fatalf("Bot login: %v, %v", ok, err)
	}
	w.pc = l.newApp("pc")
	if err := l.s.st.SetMachine(w.pc.App.ID, []byte(`{}`)); err != nil {
		t.Fatal(err)
	}
	if _, err := l.s.gate().SetType(w.pc.App.ID, api.TypeComputer); err != nil {
		t.Fatal(err)
	}
	l.want(200, "socket", "PUT", "/v1/internal/channels/"+w.a+"/people", api.People{People: []string{w.l.s.self + "/*", w.l.s.appMember(w.bot.App.ID)}}, nil)
	l.want(200, "socket", "PUT", "/v1/internal/public", api.SetPublic{Origin: "https://ir.example.com"}, nil)
	w.kumo = l.addGuest("kumo")
	if err := l.s.st.Keep("master", l.s.personID(w.kumo)); err != nil {
		t.Fatal(err)
	}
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
			id, err := l.s.st.AddWorkspace(filepath.Base(g.path), g.path)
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
		if err := l.s.setHostAccess(w.guest, store.Access{Guilds: []int64{w.groupA}}); err != nil {
			t.Fatal(err)
		}
	} else {
		l.nameLogin(w.a, w.guest)
	}
	w.webTok = l.s.webToken
	// Another Iridium linked here, its link sharing A's folder group (a group of A alone where the
	// guest has none); its login "mio" made as it first speaks, approved at once.
	shared := w.groupA
	if !folders {
		g, err := l.s.st.AddWorkspace("linked", l.work+"/linked")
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
	if _, err := l.s.links.Add(serverlink.Link{ID: "peerlink", Name: "east", URL: "http://127.0.0.1:1", Token: "x", App: peer.ID, Groups: []int64{shared}, Offered: []serverlink.Offer{{Login: "claude", Agent: api.AgentClaude}}}); err != nil {
		t.Fatal(err)
	}
	w.peer = api.Token{App: l.s.appOf(peer), Token: tok}
	// The agent of A works for the guest.
	l.s.noteOrigin(caller{Identity: l.s.webWho(w.guest, "guest")}, w.helperA, "")
	return w
}

func grantPath(m, who string) string {
	return "/v1/internal/machines/" + url.PathEscape(m) + "/access/" + url.PathEscape(who)
}

func (l *live) nameLogin(ch, login string) {
	l.t.Helper()
	if err := l.s.ch.SetPeople(ch, append(l.s.ch.People(ch), l.s.personID(login))); err != nil {
		l.t.Fatal(err)
	}
}

// T and B are the non-guest and guest used by the other accessWorld tests.
func (w *accessWorld) login(k byte) string {
	switch k {
	case 'T', 'M':
		return w.kumo
	case 'B', 'G':
		return w.guest
	}
	return w.local[k]
}

// do sends method path (an /v1/ path) with body as caller k; the status and the body.
func (w *accessWorld) do(k byte, method, path string, body []byte, ctype string) (int, string) {
	l := w.l
	client, base := l.web, l.base
	if k == 'H' || k == 'A' {
		client, base = l.sock, "http://ir"
	}
	req, err := http.NewRequest(method, base+path, bytes.NewReader(body))
	if err != nil {
		l.t.Fatal(err)
	}
	switch k {
	case 'A':
		req.Header.Set(HeaderAgent, "1")
		req.Header.Set(HeaderSession, w.helperA)
	case 'T', 'B', 'M', 'D', 'S', 'G', 'N':
		req.Header.Set("Authorization", "Bearer "+w.webTok)
		req.Header.Set(HeaderLogin, w.login(k))
		req.Header.Set(satori.HeaderPlatform, w.l.s.self)
	case 'P':
		req.Header.Set("Authorization", "Bearer "+w.bot.Token)
		req.Header.Set(HeaderLogin, "main")
		req.Header.Set(satori.HeaderPlatform, w.bot.App.ID)
	case 'C':
		req.Header.Set("Authorization", "Bearer "+w.pc.Token)
	case 'L', 'K', 'R':
		peer, login := w.peer, "mio"
		if k == 'K' {
			login = "reader"
		}
		if k == 'R' {
			peer, login = w.back, "return"
		}
		req.Header.Set("Authorization", "Bearer "+peer.Token)
		req.Header.Set(HeaderLogin, login)
		req.Header.Set(satori.HeaderPlatform, peer.App.ID)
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
	if resp.StatusCode == http.StatusOK && strings.HasSuffix(path, "/viewers") {
		return resp.StatusCode, "" // A live stream ends only when we close it.
	}
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		l.t.Fatal(err)
	}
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
	w.l.want(200, as, "POST", "/v1/meta", map[string]any{}, &m)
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
		if err := json.Unmarshal([]byte(body), &e); err != nil {
			return "invalid error response"
		}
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

// H, M and S have host-wide access. For scoped callers, probe both the
// requested channel and a channel outside the grant, plus individual agents.
func (w *accessWorld) targets(k byte, p string, r accessRow) []target {
	session := strings.HasPrefix(p, "internal/sessions/{id}")
	if strings.Contains("HMS", string(k)) {
		t := target{id: w.c, ch: w.c, agent: w.helperC, name: "C"}
		if session {
			t.id = w.helperC
		}
		return []target{t}
	}
	out := []target{{id: w.a, ch: w.a, agent: w.helperA, name: "A"}}
	if strings.Contains(p, "{id}") && (session || strings.HasPrefix(p, "internal/channels/")) || strings.Contains(r.body, "$CH") || strings.Contains(r.body, "$AGENT") || r.body == "multipart" {
		if k != 'D' {
			out = append(out, target{id: w.b, ch: w.b, agent: w.helperB, name: "B"})
		}
		if session && k != 'A' && r.agents == "" {
			agent := w.helperA
			if strings.Contains(p, "{task}") {
				agent = w.helperA2
			}
			out = append(out, target{id: agent, ch: w.a, agent: agent, name: "A's agent"})
		}
	}
	if r.agents != "" {
		// Of a session's route, A asks of A's other agent: the first is its own session.
		agent := w.helperA
		if session && k == 'A' {
			agent = w.helperA2
		}
		out = append(out, target{id: agent, ch: w.a, agent: agent, name: "A's agent", agentOK: strings.IndexByte(r.agents, k) >= 0})
		if k != 'D' {
			out = append(out, target{id: w.helperB, ch: w.b, agent: w.helperB, name: "B's agent"})
		}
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
			case strings.HasPrefix(p, "internal/apps/") && r.id == "$KUMO":
				return w.kumo
			case r.id == "$PC":
				return w.pc.App.ID
			case r.id == "$PEER":
				return w.peer.App.ID
			}
			return "nosuch"
		case "{member}":
			if strings.HasPrefix(p, "internal/github/") {
				return w.l.s.personID(w.l.s.meID())
			}
			if strings.Contains("HMS", string(k)) && method != "PATCH" || method == "DELETE" {
				return ident.AgentOf(w.l.s.self, "nobody") // not to take C's agent, or A's, out
			}
			return ident.AgentOf(w.l.s.self, t.agent)
		case "{m}":
			return store.Host
		case "{who}":
			if strings.HasPrefix(p, "internal/machines/") {
				return url.PathEscape(w.l.s.personID(w.login('N')))
			}
			return ident.AgentOf(w.l.s.self, t.agent)
		case "{app}":
			return w.l.s.self
		case "{login}":
			if r.own && w.login(k) != "" {
				return w.login(k)
			}
			return w.kumo
		case "{agent}":
			return "claude"
		case "{name}":
			return "NOSUCH"
		case "{task}":
			return w.task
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
		if err := mw.WriteField("channel_id", t.ch); err != nil {
			w.l.t.Fatal(err)
		}
		f, err := mw.CreateFormFile("file", "a.txt")
		if err != nil {
			w.l.t.Fatal(err)
		}
		if _, err := f.Write([]byte("a")); err != nil {
			w.l.t.Fatal(err)
		}
		if err := mw.Close(); err != nil {
			w.l.t.Fatal(err)
		}
		return b.Bytes(), mw.FormDataContentType()
	}
	text := "hi"
	if k == 'R' {
		text = `<at id=\"` + w.l.s.personID(w.kumo) + `\"/> hi`
	}
	del := t.ch
	switch k {
	case 'H':
		del = w.delH
	case 'M':
		del = w.delT
	case 'S':
		del = w.delS
	case 'L':
		del = w.delL
	case 'K':
		del = w.delK
	}
	s := strings.NewReplacer("$CH", t.ch, "$TEXT", text, "$WORK", atHost(w.l.work), "$HOST", atRef(""), "$KUMO", w.l.s.personID(w.kumo), "$AGENT", t.agent, "$OTHER", w.otherAgent, "$DEL", del, "$BOT", w.l.s.appMember(w.bot.App.ID)).Replace(orOf(r.body, "{}"))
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

// roles sets up the grants and returns the member whose presence opens A
// to R. Requests use the daemon's socket, web login, Bot, executor or Link.
func (w *accessWorld) roles() string {
	t, s := w.l.t, w.l.s
	t.Helper()
	w.local = map[byte]string{'D': w.l.addGuest("admin"), 'S': w.l.addGuest("shell"), 'N': w.l.addGuest("no-grants")}
	w.delS = w.l.create(200, "socket", api.NewSession{Cwd: atHost(w.l.work)})
	w.delK = w.l.create(200, "socket", api.NewSession{Cwd: atHost(w.l.work)})
	if err := s.st.Assign(w.delK, w.groupA, true); err != nil {
		t.Fatal(err)
	}
	if _, err := s.m.Send(t.Context(), w.helperA2, "BGQUIET", "web"); err != nil {
		t.Fatal(err)
	}
	w.l.waitReply("socket", w.helperA2, "ok: BGQUIET")
	st, err := s.m.State(w.helperA2)
	if err != nil || len(st.Tasks) != 1 {
		t.Fatalf("expected a running background task: %v", err)
	}
	w.task = st.Tasks[0].ID
	// A separate peer has no shared group here. Only its agent's presence
	// in A can give its login the return path.
	peer, token, err := s.gate().CreateApp("west", linkAppType)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.links.Add(serverlink.Link{ID: "returnlink", Name: "west", App: peer.ID, Token: "transport", ReceiveOnly: true}); err != nil {
		t.Fatal(err)
	}
	s.receivedAccess.Store(peer.ID, api.LinkAccess{On: true})
	w.back = api.Token{App: s.appOf(peer), Token: token}
	far := session.NewInputID()
	if err := s.keepFar(far, farRow{App: peer.ID, Login: "claude"}); err != nil {
		t.Fatal(err)
	}
	s.far.Remote(peer.ID).Seed(api.SessionState{Session: api.Session{ID: far, Agent: api.AgentClaude, Node: peer.ID}, AgentName: "West"})
	member, err := s.ch.Join(w.a, far, nil, "", false)
	if err != nil {
		t.Fatal(err)
	}

	for _, row := range []struct {
		machine, who string
		grant        store.Access
	}{
		{store.Host, s.personID(w.login('D')), store.Access{Admin: true, All: true}},
		{store.Host, s.personID(w.login('S')), store.Access{Admin: true, Bash: true, All: true}},
		{"link:peerlink", s.loginID(w.peer.App.ID, "mio"), store.Access{Admin: true, Bash: true, All: true}},
		{"link:peerlink", s.loginID(w.peer.App.ID, "reader"), store.Access{Guilds: []int64{w.groupA}}},
	} {
		if err := s.st.ChangeAccess(row.machine, row.who, "", &row.grant); err != nil {
			t.Fatal(err)
		}
	}
	return member.Member
}

type computerCase struct {
	name                      string
	shared, withLink, unowned bool
}

// A real executor confined to its test directory. A Link with the same
// display name must not take over the Computer's paths or grant access to it.
func testComputerAccess(t *testing.T, tc computerCase) {
	b := startBoxNamed(t, "desk")
	l := b.l
	s := l.s
	b.computer()
	ch := l.create(200, "socket", api.NewSession{Agent: api.AgentClaude, Cwd: atHost(l.work)})
	previous := l.agentOf(ch)
	l.want(200, "socket", "PUT", "/v1/internal/public", api.SetPublic{Origin: "https://ir.example.com"}, nil)
	owner := l.addGuest("owner")
	if err := s.st.Keep("master", s.personID(owner)); err != nil {
		t.Fatal(err)
	}
	w := &accessWorld{
		l: l, webTok: s.webToken, kumo: owner, guest: l.addGuest("shared"), helperA: previous,
		local: map[byte]string{'N': l.addGuest("other"), 'D': l.addGuest("admin")},
		pc:    api.Token{Token: b.token},
	}
	if err := s.setHostAccess(w.login('D'), store.Access{Admin: true}); err != nil {
		t.Fatal(err)
	}
	master := owner
	if tc.unowned {
		master = ""
	}
	if _, err := s.gate().SetManualOwner(b.id, s.meID(), master); err != nil {
		t.Fatal(err)
	}
	if tc.shared {
		if err := s.st.Keep("computerUsers:"+b.id, fmt.Sprintf(`[%q]`, w.guest)); err != nil {
			t.Fatal(err)
		}
	}
	path := place.Key(place.Place{App: b.id, Path: b.root})
	group, err := s.st.AddWorkspace("private", path)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.st.Assign(ch, group, true); err != nil {
		t.Fatal(err)
	}
	if err := s.st.Assign(previous, group, true); err != nil {
		t.Fatal(err)
	}
	who := s.personID(owner)
	if err := s.st.AddUsage(store.Usage{Terminal: who, Session: previous, Agent: "claude", Machine: b.id, Via: b.id, Input: 42}); err != nil {
		t.Fatal(err)
	}
	if tc.withLink {
		peer, token, err := s.gate().CreateApp("desk", linkAppType)
		if err != nil {
			t.Fatal(err)
		}
		w.peer = api.Token{App: s.appOf(peer), Token: token}
		if _, err := s.links.Add(serverlink.Link{ID: "desk-link", App: peer.ID, Name: "desk", Offered: []serverlink.Offer{{Login: "claude", Agent: api.AgentClaude}}}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.st.Keep(upgradePrefix+"0.3.0-access", ""); err != nil {
		t.Fatal(err)
	}
	s.upgrade(gatedUpgrades)
	if s.st.Kept(upgradePrefix+"0.3.0-access") == "" {
		t.Error("host and Computer access upgrade did not complete")
	}
	report, err := os.ReadFile(filepath.Join(s.cfg.StatePath(), "iridium.access.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(report, []byte(b.id)) || !bytes.Contains(report, []byte(who)) || tc.withLink && !bytes.Contains(report, []byte("desk-link")) || bytes.Contains(report, []byte(b.token)) {
		t.Error("access report must identify the original login and connections without credentials")
	}
	if old := s.st.Kept("computerUsers:" + b.id); old != "" {
		t.Error("legacy Computer shares still present after upgrade")
	}
	if info, ok := s.gate().Endpoint(b.id); !ok || info.Owner != master || !info.OwnerManual || info.Type != api.TypeComputer {
		t.Error("computer identity or owner changed")
	}
	if code, _ := w.do('C', "PUT", "/v1/internal/exec/name", []byte(`{"name":"desk"}`), ""); code != 200 {
		t.Errorf("original Computer token: %d", code)
	}
	if ws, err := s.st.Workspace(group); err != nil || ws.Path != path || s.st.Overlay(previous).Workspace != group || s.st.Overlay(ch).Workspace != group || !s.ch.In(ch, previous) {
		t.Errorf("folder or session moved: %+v %v", ws, err)
	}
	usage, err := s.st.UsageSince(0)
	if err != nil || !slices.ContainsFunc(usage, func(u store.Usage) bool {
		return u.Session == previous && u.Machine == b.id && u.Via == b.id && u.Terminal == who && u.Input == 42
	}) {
		t.Errorf("usage attribution: %v, %v", usage, err)
	}
	if tc.withLink {
		link, ok := s.links.Get("desk-link")
		if !ok || link.App != w.peer.App.ID || link.App == b.id || len(link.Offered) != 1 || link.Offered[0].Agent != api.AgentClaude {
			t.Error("independent Link lost its offer")
		}
	}
	check := func(k byte, name string, allow bool) {
		t.Helper()
		code, raw := w.do(k, "GET", "/v1/internal/apps", nil, "")
		var apps api.Apps
		if err := json.Unmarshal([]byte(raw), &apps); err != nil || code != 200 {
			t.Fatalf("%s: apps %d: %v", name, code, err)
		}
		i := slices.IndexFunc(apps.Apps, func(a api.App) bool { return a.ID == b.id })
		visible := allow
		if (i >= 0) != visible {
			t.Errorf("%s: connection visible=%v, want %v", name, i >= 0, visible)
		}
		if i >= 0 && (apps.Apps[i].Computer == nil || len(apps.Apps[i].Computer.Agents) != 0) {
			t.Errorf("%s: expected a Computer with no agents", name)
		}
		want := 403
		if allow {
			want = 200
		}
		root := atComputer("desk", b.root)
		list := "/v1/internal/folders?path=" + url.QueryEscape(root)
		probe := func(as byte, dir string) {
			t.Helper()
			if code, _ := w.do(as, "GET", list, nil, ""); code != want {
				t.Errorf("%s: list folders %d, want %d", dir, code, want)
			}
			req, err := json.Marshal(api.NewFolder{Path: root, Name: dir})
			if err != nil {
				t.Fatal(err)
			}
			if code, _ := w.do(as, "POST", "/v1/internal/folders", req, ""); code != want {
				t.Errorf("%s: create folder %d, want %d", dir, code, want)
			}
			_, err = os.Stat(filepath.Join(b.root, dir))
			if allow && err != nil || !allow && !os.IsNotExist(err) {
				t.Errorf("%s: unexpected write result: %v", dir, err)
			}
		}
		probe(k, name)
		if login := w.login(k); login != "" {
			if code, _ := w.do(k, "GET", "/v1/internal/web/files?path="+url.QueryEscape(root), nil, ""); code != want {
				t.Errorf("%s: browse files %d, want %d", name, code, want)
			}
			id := s.webWho(login, name)
			s.noteOrigin(caller{Identity: id}, w.helperA, "")
			probe('A', name+"-agent")
			available := s.usable(caller{Identity: id, agent: true, session: w.helperA})
			if got := slices.ContainsFunc(available, func(pc api.CallComputer) bool { return pc.Name == "desk" }); got != allow {
				t.Errorf("%s: Computer available to agent=%v, want %v", name, got, allow)
			}
		}
	}
	check('M', "owner", !tc.unowned)
	check('G', "shared", tc.shared)
	if tc.shared {
		// Its owner's agent neither shares nor unshares it; its owner does, on its roster.
		for method, user := range map[string]string{"PUT": w.login('N'), "DELETE": w.guest} {
			if code, _ := w.do('A', method, grantPath(b.id, s.personID(user)), []byte(`{"bash":true}`), ""); code != 403 {
				t.Errorf("owner agent %s: %d", method, code)
			}
		}
		if code, _ := w.do('M', "DELETE", grantPath(b.id, s.personID(w.guest)), nil, ""); code != 200 {
			t.Errorf("owner unshares its computer: %d", code)
		}
		check('G', "unshared-g", false)
		if code, _ := w.do('M', "PUT", grantPath(b.id, s.personID(w.guest)), []byte(`{"bash":true}`), ""); code != 200 {
			t.Errorf("owner shares its computer: %d", code)
		}
		check('G', "shared-again", true)
	}
	check('N', "unshared", false)
	check('D', "admin", false)
	check('H', "host", false)
	if !tc.unowned {
		for _, k := range []byte("DH") {
			for _, who := range []string{s.personID(w.login('D')), ""} {
				if code, _ := w.do(k, "PUT", "/v1/internal/machines/"+b.id+"/master", []byte(fmt.Sprintf(`{"who":%q}`, who)), ""); code != 403 {
					t.Errorf("master change by %c: %d, want 403", k, code)
				}
			}
			for _, body := range []string{`{}`, `{"clear":true}`} {
				if code, _ := w.do(k, "PUT", "/v1/internal/apps/"+b.id+"/owner", []byte(body), ""); code != 403 {
					t.Errorf("owner change by %c: %d, want 403", k, code)
				}
			}
		}
		if info, ok := s.gate().Endpoint(b.id); !ok || info.Owner != owner {
			t.Error("private owner changed")
		}
	}
	if tc.withLink {
		check('L', "linked", false)
	}
}

func TestAccessTable(t *testing.T) {
	for _, scope := range []struct{ name, callers string }{
		{"Host", hostCallers}, {"Link", linkCallers}, {"Return", returnCaller},
	} {
		t.Run(scope.name, func(t *testing.T) {
			w := newAccessWorldAs(t, true)
			member := w.roles()
			accessTableOf(t, w, scope.callers)
			if scope.callers != returnCaller {
				return
			}
			if err := w.l.s.ch.Leave(w.a, member); err != nil {
				t.Fatal(err)
			}
			body := []byte(fmt.Sprintf(`{"channel_id":%q}`, w.a))
			code, raw := w.do('R', "POST", "/v1/message.list", body, "")
			if outcome(code, raw, false) != "no" {
				t.Errorf("return access after the last peer agent left: %d", code)
			}
		})
	}
	for _, tc := range []computerCase{
		{name: "PrivateComputer"},
		{name: "SharedComputer", shared: true},
		{name: "ComputerAndLink", shared: true, withLink: true},
		{name: "UnownedComputer", unowned: true},
	} {
		t.Run(tc.name, func(t *testing.T) { testComputerAccess(t, tc) })
	}
}

func TestAccessRouteCoverage(t *testing.T) {
	routes := routesOf()
	for _, route := range routes {
		if _, ok := accessTable[route]; !ok {
			t.Errorf("%s: missing access row", route)
		}
	}
	for route, r := range accessTable {
		if !slices.Contains(routes, route) {
			t.Errorf("%s: a row for no route", route)
		}
		for _, k := range r.who + r.agents {
			if !strings.ContainsRune(accessCallers, k) {
				t.Errorf("%s: unknown access column %c", route, k)
			}
		}
	}
	t.Logf("%d routes, %d rows, %d callers", len(routes), len(accessTable), len(accessCallers))
}

// Listing and opening a channel must agree, including the return path.
func (w *accessWorld) checkVisible(k byte, raw string) {
	t := w.l.t
	t.Helper()
	var rows []api.Session
	if err := json.Unmarshal([]byte(raw), &rows); err != nil {
		t.Fatal(err)
	}
	for _, scope := range []struct{ channel, name, visible string }{
		{w.a, "A", accessTable["POST channel.get"].who}, {w.b, "B", "HMDS"},
	} {
		seen := slices.ContainsFunc(rows, func(row api.Session) bool { return row.ID == scope.channel })
		if want := strings.IndexByte(scope.visible, k) >= 0; seen != want {
			t.Errorf("GET internal/sessions by %c: channel %s visible=%v, want %v", k, scope.name, seen, want)
		}
	}
}

func accessTableOf(t *testing.T, w *accessWorld, callers string) {
	routes := routesOf()
	print := os.Getenv("TRUST_TABLE") != ""
	var lines []string
	counts := map[string]int{}
	cells := 0
	for _, route := range routes {
		r := accessTable[route]
		method, p, _ := strings.Cut(route, " ")
		var got []string
		for i := range len(callers) {
			k := callers[i]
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
				if route == "POST message.create" && allowed && j == 0 && code != 200 && o == "ok" {
					t.Errorf("message.create by %c: %d, want 200", k, code)
				}
				if route == "GET internal/sessions" && allowed && code == 200 {
					w.checkVisible(k, raw)
				}
				want := "no"
				if allowed && j == 0 || tg.agentOK {
					want = "ok"
				}
				cells++
				counts[fmt.Sprintf("%c %s", k, o)]++
				if code >= 500 {
					t.Errorf("%s by %c of %s: unexpected HTTP %d", route, k, tg.name, code)
				}
				got = append(got, fmt.Sprintf("%c:%s=%d:%s", k, tg.name, code, o))
				if o != want {
					t.Errorf("%s by %c of %s: %d (%s), want %s", route, k, tg.name, code, o, want)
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
