// Generated from internal/fault by go generate ./internal/fault. Do not edit.

/** Every cause the server answers a refusal with. told: its message says the cause itself and is
 *  shown as it is; any other has words here, code.<code> (faults.ts). */
export const FAULTS = {
  /** a device added by another lets none in */
  added_device: { told: false },
  /** the agent is archived; restore it to wake */
  agent_archived: { told: false },
  /** the agent's process stops after an interrupt */
  agent_ending: { told: false },
  /** the agent's program is not signed in there */
  agent_signed_out: { told: true },
  /** the message has been gone on with already */
  already_gone_on: { told: false },
  /** that Iridium is linked here already */
  already_linked: { told: false },
  /** it is shared to that Iridium already */
  already_offered: { told: false },
  /** the passkey is bound already */
  already_registered: { told: false },
  /** answered already */
  answered: { told: false },
  /** the app's ask to log in ran out */
  app_expired: { told: false },
  /** 允许申请 is off: an application can be deleted, not allowed */
  apply_off: { told: false },
  /** the approvers approve each other */
  approver_loop: { told: false },
  /** the passkey is not right */
  auth_failed: { told: false },
  /** a face is a PNG, JPEG or WebP */
  avatar_format: { told: false },
  /** a face is at most 2 MB */
  avatar_too_large: { told: false },
  /** not an Iridium's address */
  bad_address: { told: true },
  /** not a list of approvers */
  bad_approvers: { told: false },
  /** a wrong code */
  bad_code: { told: false },
  /** not a colour tag */
  bad_color: { told: false },
  /** not a whole ID */
  bad_id: { told: true },
  /** not a device's key */
  bad_key: { told: false },
  /** not a login's ID */
  bad_login: { told: false },
  /** not a name (nameError says which rule) */
  bad_name: { told: false },
  /** not a member's name */
  bad_nick: { told: false },
  /** not the ID of a node of the pair */
  bad_node: { told: true },
  /** not what a script or a member wakes on */
  bad_on: { told: true },
  /** not an act */
  bad_op: { told: true },
  /** the page is not at this Iridium's own address */
  bad_origin: { told: false },
  /** an appearance pack that cannot be read */
  bad_pack: { told: true },
  /** not a path */
  bad_path: { told: false },
  /** not a place (/@ir/<computer>@<node>/<path>) */
  bad_place: { told: true },
  /** the device's key is not right */
  bad_proof: { told: false },
  /** not owner/repo#number */
  bad_pull: { told: false },
  /** what was asked is not right: the message says what */
  bad_request: { told: true },
  /** not an adb serial */
  bad_serial: { told: false },
  /** not a person of a linked Iridium */
  bad_there: { told: true },
  /** GitHub takes no such TOKEN */
  bad_token: { told: true },
  /** not a URL taken here */
  bad_url: { told: true },
  /** not a value taken (64 KiB at most) */
  bad_value: { told: false },
  /** not a wait */
  bad_wait: { told: true },
  /** the channel has words the agent has not read */
  behind: { told: true },
  /** the passkey was not bound */
  bind_failed: { told: false },
  /** no passkey can be bound now */
  bind_unavailable: { told: false },
  /** the Bot has a TOKEN already */
  bot_connected: { told: false },
  /** the login is bound already */
  bound: { told: false },
  /** built in, not changed */
  built_in: { told: false },
  /** the same work is under way */
  busy: { told: false },
  /** a mode that asks nobody needs Bash */
  bypass_mode: { told: true },
  /** the bytes came damaged */
  checksum: { told: false },
  /** another agent has a similar colour */
  color_taken: { told: false },
  /** a computer is shared by its owner */
  computer_owner: { told: true },
  /** another Iridium linked here has the computer's name */
  computer_taken: { told: false },
  /** it was changed otherwise meanwhile */
  conflict: { told: false },
  /** another script is at work in that app, or for that session */
  cu_busy: { told: false },
  /** computer use is off there */
  cu_denied: { told: false },
  /** no computer use on that computer */
  cu_not_supported: { told: true },
  /** screen capture stopped on that computer */
  cu_stopped: { told: false },
  /** declined at that computer, or no one answered there */
  declined: { told: false },
  /** the computer refuses that path or act */
  denied: { told: false },
  /** the direct link is off */
  direct_off: { told: false },
  /** the file changed since it was read */
  edited: { told: false },
  /** the session runs in another program */
  elsewhere: { told: false },
  /** the task it was for ended */
  ended: { told: false },
  /** something is there already */
  exists: { told: false },
  /** it ran out */
  expired: { told: false },
  /** another Iridium runs the agent, and names it */
  far_nick: { told: false },
  /** the file changed or went since it was attached */
  file_changed: { told: false },
  /** the passkey's ceremony ran out */
  flow_expired: { told: false },
  /** the public address's set-up is at another step */
  flow_state: { told: true },
  /** the session's folder is gone */
  folder_gone: { told: false },
  /** as no_permission */
  forbidden: { told: true },
  /** past the third Iridium on the way */
  fourth_hop_refused: { told: false },
  /** GitHub's own answer */
  github: { told: true },
  /** the two logins have different GitHub accounts: one is to be chosen */
  github_choice: { told: false },
  /** a linked Iridium did not say its GitHub accounts */
  github_lookup_failed: { told: true },
  /** this Iridium is older than the other one takes */
  here_old: { told: false },
  /** a cause none registered: logged */
  internal: { told: true },
  /** the invite is used, ran out, or is none */
  invalid_invite: { told: false },
  /** the last login with a passkey stays */
  last_passkey: { told: false },
  /** the command line is over Windows' limit */
  line_too_long: { told: true },
  /** the headers name another login than the caller's */
  login_mismatch: { told: true },
  /** it is done as a login */
  login_needed: { told: true },
  /** in the channel already */
  member: { told: false },
  /** another HTTP method */
  method: { told: true },
  /** as method, of a profile's route */
  method_not_allowed: { told: true },
  /** several GitHub accounts fit */
  multiple_github: { told: true },
  /** the name is taken */
  name_taken: { told: false },
  /** a person gave the name, no agent changes it */
  named: { told: false },
  /** a member has the name */
  nick_taken: { told: false },
  /** the agent said no default model */
  no_default_model: { told: false },
  /** no DSH Desktop is connected here */
  no_desktop: { told: true },
  /** only a browser and the host have a device */
  no_device: { told: true },
  /** no binding under way */
  no_flow: { told: false },
  /** no GitHub account bound */
  no_github: { told: true },
  /** that computer takes no grant from here */
  no_grant: { told: true },
  /** no link back is owed to that Iridium */
  no_link_back: { told: true },
  /** an app's TOKEN or a person's login is needed */
  no_login: { told: true },
  /** this Iridium has no login to use the other one as */
  no_own_login: { told: true },
  /** no passkey is bound here yet */
  no_passkey: { told: false },
  /** the caller lacks the right: the message says which, and who gives it */
  no_permission: { told: true },
  /** no managed processes on this Iridium */
  no_proc_host: { told: false },
  /** this Iridium joins no other */
  no_runtime: { told: true },
  /** command lines are off at that computer */
  no_shell: { told: true },
  /** no such agent */
  no_such_agent: { told: false },
  /** no such route */
  no_such_api: { told: true },
  /** no such app */
  no_such_app: { told: false },
  /** the ask is no longer open */
  no_such_ask: { told: false },
  /** no such pair of logins */
  no_such_bind: { told: false },
  /** the ask has no such button */
  no_such_button: { told: false },
  /** no such channel, or a session is none */
  no_such_channel: { told: false },
  /** no one waits by that code */
  no_such_code: { told: false },
  /** no computer of that name */
  no_such_computer: { told: false },
  /** no such device */
  no_such_device: { told: false },
  /** no such file */
  no_such_file: { told: false },
  /** no such group */
  no_such_guild: { told: false },
  /** no such picture */
  no_such_image: { told: false },
  /** the message waits in no queue */
  no_such_input: { told: false },
  /** no such invite */
  no_such_invite: { told: false },
  /** no such link */
  no_such_link: { told: false },
  /** no such login */
  no_such_login: { told: false },
  /** no such member */
  no_such_member: { told: false },
  /** no such message */
  no_such_message: { told: false },
  /** the request is gone */
  no_such_need: { told: false },
  /** no Iridium of that name */
  no_such_node: { told: false },
  /** no such appearance pack */
  no_such_pack: { told: false },
  /** no such passkey */
  no_such_passkey: { told: false },
  /** no such path */
  no_such_path: { told: false },
  /** no such phone */
  no_such_phone: { told: false },
  /** no such process */
  no_such_proc: { told: false },
  /** no such request to pair */
  no_such_request: { told: false },
  /** no such command line run */
  no_such_run: { told: false },
  /** no such script */
  no_such_script: { told: false },
  /** no such credential */
  no_such_secret: { told: false },
  /** no such session */
  no_such_session: { told: false },
  /** no such terminal */
  no_such_terminal: { told: false },
  /** no such person */
  no_such_user: { told: false },
  /** no such web page */
  no_such_webpage: { told: false },
  /** no such group (by its place) */
  no_such_workspace: { told: false },
  /** no terminal opens at that computer */
  no_terminal: { told: true },
  /** this Iridium does not update itself */
  no_updater: { told: false },
  /** a linked Iridium's logins go with its link */
  node_login: { told: false },
  /** another Iridium is not connected */
  node_offline: { told: false },
  /** another Iridium is connected, its sessions connection is not (too slow, or reconnecting) */
  node_sessions_down: { told: false },
  /** the call went to another Iridium, with no answer before it ended: it may have run */
  node_unanswered: { told: false },
  /** another Iridium restarts for an update */
  node_updating: { told: false },
  /** not a Word, Excel or PowerPoint file that can be read (an older format, broken, or under a password) */
  not_document: { told: false },
  /** not a file */
  not_file: { told: false },
  /** nothing there */
  not_found: { told: false },
  /** this Iridium runs none of it */
  not_here: { told: true },
  /** not a picture that can be shown small */
  not_image: { told: false },
  /** the agent's program is not on that computer */
  not_installed: { told: false },
  /** this computer is not joined to it */
  not_joined: { told: true },
  /** the session's agent is not running */
  not_live: { told: false },
  /** no login in this window */
  not_logged_in: { told: false },
  /** only internal: URLs */
  not_proxied: { told: true },
  /** no public address */
  not_public: { told: false },
  /** only what a member said is taken back */
  not_recallable: { told: false },
  /** another Iridium shares no agent with this login */
  not_shared: { told: false },
  /** it is not in the record yet */
  not_yet: { told: false },
  /** another agent's record */
  not_yours: { told: true },
  /** a computer is not connected */
  offline: { told: false },
  /** the session ran at another computer, where agents run no more */
  other_computer: { told: false },
  /** outside the folders allowed */
  outside: { told: false },
  /** a web page cannot show this Iridium itself */
  own_port: { told: true },
  /** the pack is another member's */
  pack_taken: { told: false },
  /** another Iridium is older than what was asked takes */
  peer_old: { told: false },
  /** command failed on phone */
  phone_command_failed: { told: false },
  /** phone disconnected */
  phone_disconnected: { told: false },
  /** phone is locked with a passcode; unlock it on the phone first */
  phone_locked: { told: false },
  /** adb not found on computer */
  phone_no_adb: { told: false },
  /** command lines are off on computer */
  phone_no_shell: { told: false },
  /** phone screen is off */
  phone_screen_off: { told: false },
  /** touch is blocked on this screen (FLAG_SECURE); use the navigation buttons below */
  phone_secure: { told: false },
  /** that phone is added on that computer already */
  phone_taken: { told: false },
  /** allow USB debugging on the phone */
  phone_unauthorized: { told: false },
  /** the scan is out of date */
  preview_expired: { told: false },
  /** the Iridium there is from before ir ps */
  ps_unsupported: { told: true },
  /** the public address or its tunnel failed */
  public_failed: { told: true },
  /** this Iridium has no public address set up here */
  public_off: { told: false },
  /** subscription quota limit reached */
  quota_limit: { told: true },
  /** the process is not managed here */
  read_only_proc: { told: false },
  /** the Iridium at that computer is too old to serve only some folders */
  scoped_files_unsupported: { told: false },
  /** the channel's folder is at another computer, where no script runs */
  script_away: { told: false },
  /** the channel has a script of that name */
  script_name_taken: { told: false },
  /** several persons fit: name one */
  several: { told: true },
  /** this Iridium is starting */
  starting: { told: false },
  /** the process did not stop in time */
  stop_timeout: { told: false },
  /** a subagent's session is only read */
  subagent: { told: false },
  /** sync updates are off for that Iridium */
  sync_off: { told: false },
  /** the computer's own system refused it (its files' permissions) */
  system_denied: { told: false },
  /** no answer in time */
  timeout: { told: false },
  /** over the size allowed */
  too_large: { told: true },
  /** too many tries */
  too_many: { told: false },
  /** too many wait to be let in */
  too_many_pending: { told: false },
  /** not logged in */
  unauthenticated: { told: false },
  /** not to be had just now */
  unavailable: { told: false },
  /** a device bound to no key cannot be renewed */
  unbound_device: { told: false },
  /** the agent cannot do it */
  unsupported: { told: false },
  /** a body of a type not taken */
  unsupported_media_type: { told: true },
  /** the latest version runs */
  up_to_date: { told: false },
  /** the update could not be read or installed */
  update_failed: { told: true },
  /** the upload is not where the chunk says */
  upload_state: { told: false },
  /** another program or Iridium answered with an error: the message is its own */
  upstream: { told: true },
  /** that Windows computer runs no sh */
  use_cmd_or_ps: { told: true },
  /** cmd and ps are for Windows */
  use_sh: { told: true },
  /** not the number shown on the other device */
  wrong_number: { told: false },
} as const;
