#!/usr/bin/env python3
"""Zero-dependency Iridium personal computer connector for macOS & Linux.

Speaks the Iridium executor WebSocket JSON protocol (wire v1):
  - hello handshake
  - fs.stat / fs.stat.browser / fs.list / fs.list.browser / fs.read / fs.read.browser
  - fs.commit / fs.write / fs.write.part / fs.write.done / fs.write.drop / fs.mkdir
  - run / run.stop (with run.out & run.exit events)
  - term.open / term.in / term.resize / term.close / term.list / term.attach (real PTY)
  - grant (shell / roots)
"""

import base64
import errno
import fcntl
import hashlib
import json
import os
import platform
import pty
import re
import select
import signal
import socket
import ssl
import stat
import struct
import subprocess
import sys
import tempfile
import termios
import threading
import time
import urllib.error
import urllib.parse
import urllib.request

MAX_READ = 4 * 1024 * 1024
TERM_RING_MAX = 256 * 1024
TERM_EXITED_TTL = 600.0
SECRET_PLACEHOLDER = "(secret kept at the executor)"
SECRET_SUBSTRS = (
    "KEY", "TOKEN", "SECRET", "PASSW", "CREDENTIAL", "COOKIE", "AUTH", "SESSION", "PRIVATE",
)
SECRET_PREFIXES = (
    "DEEPSEEK_", "ANTHROPIC_", "OPENAI_", "AWS_", "AZURE_", "GOOGLE_", "GH_", "GITHUB_", "NPM_", "HF_",
)
STRIP_ENV = {
    "IRIDIUM_SESSION", "IRIDIUM_SOCKET", "IRIDIUM_CONFIG", "IRIDIUM_URL", "IRIDIUM_TOKEN",
}


class WireError(Exception):
    def __init__(self, code, message):
        super().__init__(message)
        self.code = code
        self.message = message


def norm_os():
    s = platform.system().lower()
    if s == "darwin":
        return "darwin"
    if s == "windows":
        return "windows"
    return "linux"


def norm_arch():
    m = platform.machine().lower()
    if m in ("x86_64", "amd64"):
        return "amd64"
    if m in ("arm64", "aarch64"):
        return "arm64"
    return m or "amd64"


def default_name():
    host = socket.gethostname().split(".")[0]
    cleaned = re.sub(r"[^A-Za-z0-9_-]", "", host)[:12]
    return cleaned or "computer"


def state_dir():
    base = os.environ.get("XDG_DATA_HOME") or os.path.join(os.path.expanduser("~"), ".local", "share")
    d = os.path.join(base, "iridium-connect")
    os.makedirs(d, mode=0o700, exist_ok=True)
    return d


def scrub_env():
    out = []
    for k, v in os.environ.items():
        if k in STRIP_ENV:
            continue
        ku = k.upper()
        if any(s in ku for s in SECRET_SUBSTRS) or any(ku.startswith(p) for p in SECRET_PREFIXES):
            out.append(f"{k}={SECRET_PLACEHOLDER}")
        else:
            out.append(f"{k}={v}")
    return out


def restore_env(env_list):
    if not env_list:
        return dict(os.environ)
    res = {}
    for item in env_list:
        if "=" not in item:
            continue
        k, v = item.split("=", 1)
        if v == SECRET_PLACEHOLDER:
            if k in os.environ:
                res[k] = os.environ[k]
        else:
            res[k] = v
    return res


def map_os_error(exc):
    err = getattr(exc, "errno", None)
    if err == errno.ENOENT:
        return WireError("not_found", str(exc))
    if err == errno.EEXIST:
        return WireError("exists", str(exc))
    if err in (errno.EACCES, errno.EPERM):
        return WireError("no_permission", str(exc))
    return WireError("failed", str(exc))


class WSRefused(Exception):
    pass


class WSClient:
    """Minimal RFC 6455 WebSocket client using Python stdlib sockets + ssl."""

    def __init__(self, url, token):
        self.url = url
        self.token = token
        self.sock = None
        self._buf = bytearray()
        self._wlock = threading.Lock()
        self.closed = False

    def connect(self):
        u = urllib.parse.urlparse(self.url)
        tls = u.scheme == "wss"
        host = u.hostname
        port = u.port or (443 if tls else 80)
        path = u.path or "/"
        if u.query:
            path += "?" + u.query
        raw = socket.create_connection((host, port), timeout=15)
        if tls:
            ctx = ssl.create_default_context()
            raw = ctx.wrap_socket(raw, server_hostname=host)
        raw.settimeout(None)
        key = base64.b64encode(os.urandom(16)).decode("ascii")
        host_hdr = host if (port == (443 if tls else 80)) else f"{host}:{port}"
        req = (
            f"GET {path} HTTP/1.1\r\n"
            f"Host: {host_hdr}\r\n"
            f"User-Agent: iridium-connect/1\r\n"
            f"Upgrade: websocket\r\n"
            f"Connection: Upgrade\r\n"
            f"Sec-WebSocket-Key: {key}\r\n"
            f"Sec-WebSocket-Version: 13\r\n"
            f"Authorization: Bearer {self.token}\r\n"
            f"\r\n"
        )
        raw.sendall(req.encode("utf-8"))
        hdr = bytearray()
        while b"\r\n\r\n" not in hdr:
            chunk = raw.recv(4096)
            if not chunk:
                raw.close()
                raise ConnectionError("connection closed during WebSocket handshake")
            hdr.extend(chunk)
            if len(hdr) > 65536:
                raw.close()
                raise ConnectionError("WebSocket handshake header too large")
        sep = hdr.index(b"\r\n\r\n")
        head = bytes(hdr[:sep]).decode("iso-8859-1", errors="replace")
        self._buf = bytearray(hdr[sep + 4:])
        status_line = head.split("\r\n", 1)[0]
        parts = status_line.split(" ", 2)
        code = int(parts[1]) if len(parts) >= 2 and parts[1].isdigit() else 0
        if code == 401:
            raw.close()
            raise WSRefused("token rejected (401)")
        if code != 101:
            raw.close()
            raise ConnectionError(f"WebSocket upgrade failed: {status_line}")
        self.sock = raw

    def _read_exact(self, n):
        while len(self._buf) < n:
            chunk = self.sock.recv(max(4096, n - len(self._buf)))
            if not chunk:
                raise EOFError("WebSocket closed")
            self._buf.extend(chunk)
        out = bytes(self._buf[:n])
        del self._buf[:n]
        return out

    def _send_frame(self, opcode, payload):
        if self.closed or self.sock is None:
            return
        data = payload if isinstance(payload, (bytes, bytearray)) else payload.encode("utf-8")
        mask = os.urandom(4)
        n = len(data)
        header = bytearray([0x80 | opcode])
        if n < 126:
            header.append(0x80 | n)
        elif n < 65536:
            header.append(0x80 | 126)
            header.extend(struct.pack("!H", n))
        else:
            header.append(0x80 | 127)
            header.extend(struct.pack("!Q", n))
        header.extend(mask)
        masked = bytes(b ^ mask[i & 3] for i, b in enumerate(data))
        with self._wlock:
            if not self.closed and self.sock is not None:
                self.sock.sendall(bytes(header) + masked)

    def send_json(self, obj):
        self._send_frame(0x1, json.dumps(obj, separators=(",", ":")).encode("utf-8"))

    def recv_json(self):
        fragments = []
        frag_op = None
        while True:
            b0, b1 = self._read_exact(2)
            fin = (b0 & 0x80) != 0
            op = b0 & 0x0F
            masked = (b1 & 0x80) != 0
            length = b1 & 0x7F
            if length == 126:
                length = struct.unpack("!H", self._read_exact(2))[0]
            elif length == 127:
                length = struct.unpack("!Q", self._read_exact(8))[0]
            mask = self._read_exact(4) if masked else None
            payload = self._read_exact(length)
            if mask:
                payload = bytes(b ^ mask[i & 3] for i, b in enumerate(payload))
            if op == 0x8:  # close
                try:
                    self._send_frame(0x8, b"")
                except Exception:
                    pass
                raise EOFError("WebSocket close frame")
            if op == 0x9:  # ping
                self._send_frame(0xA, payload)
                continue
            if op == 0xA:  # pong
                continue
            if op != 0x0:
                frag_op = op
                fragments = [payload]
            else:
                fragments.append(payload)
            if fin and frag_op in (0x1, 0x2):
                raw = b"".join(fragments)
                return json.loads(raw.decode("utf-8"))

    def close(self):
        self.closed = True
        if self.sock is not None:
            try:
                self.sock.shutdown(socket.SHUT_RDWR)
            except Exception:
                pass
            try:
                self.sock.close()
            except Exception:
                pass
            self.sock = None


class PtyTerm:
    def __init__(self, term_id, params, emit):
        self.id = term_id
        self.params = params
        self.emit = emit
        self.started = int(time.time() * 1000)
        self.lock = threading.Lock()
        self.buf = bytearray()
        self.base = 0
        self.end = 0
        self.exit_info = None
        self.exited_at = 0.0
        self.attached = False
        self.master_fd = -1
        self.proc = None

    def start(self):
        cols = max(1, int(self.params.get("cols") or 80))
        rows = max(1, int(self.params.get("rows") or 24))
        cwd = self.params.get("cwd") or os.path.expanduser("~")
        if not os.path.isdir(cwd):
            raise WireError("not_found", f"no such directory: {cwd}")
        line = self.params.get("line") or ""
        shell = os.environ.get("SHELL") or "/bin/sh"
        argv = ["/bin/sh", "-c", line] if line else [shell]
        env = dict(os.environ)
        env.setdefault("TERM", "xterm-256color")
        env.setdefault("COLORTERM", "truecolor")
        if self.params.get("agent"):
            env["PAGER"] = "cat"
            env["GIT_PAGER"] = "cat"
        master_fd, slave_fd = pty.openpty()
        try:
            fcntl.ioctl(slave_fd, termios.TIOCSWINSZ, struct.pack("HHHH", rows, cols, 0, 0))
            self.proc = subprocess.Popen(
                argv,
                cwd=cwd,
                env=env,
                stdin=slave_fd,
                stdout=slave_fd,
                stderr=slave_fd,
                preexec_fn=os.setsid,
                close_fds=True,
            )
        except Exception as exc:
            os.close(master_fd)
            os.close(slave_fd)
            raise map_os_error(exc)
        os.close(slave_fd)
        self.master_fd = master_fd
        threading.Thread(target=self._pump, daemon=True).start()

    def _pump(self):
        try:
            while True:
                r, _, _ = select.select([self.master_fd], [], [], 0.5)
                if not r:
                    if self.proc.poll() is not None:
                        break
                    continue
                try:
                    data = os.read(self.master_fd, 16384)
                except OSError:
                    break
                if not data:
                    break
                with self.lock:
                    at = self.end
                    self.buf.extend(data)
                    self.end += len(data)
                    if len(self.buf) > TERM_RING_MAX:
                        drop = len(self.buf) - TERM_RING_MAX
                        del self.buf[:drop]
                        self.base += drop
                    should_emit = self.attached
                if should_emit:
                    self.emit("term.out", {
                        "term": self.id,
                        "at": at,
                        "data": base64.b64encode(data).decode("ascii"),
                    })
        finally:
            try:
                os.close(self.master_fd)
            except OSError:
                pass
            self.master_fd = -1
            rc = self.proc.wait()
            ev = {"term": self.id}
            if rc < 0:
                sig = -rc
                try:
                    ev["signal"] = signal.Signals(sig).name.removeprefix("SIG")
                except Exception:
                    ev["signal"] = str(sig)
            else:
                ev["code"] = rc
            with self.lock:
                self.exit_info = ev
                self.exited_at = time.time()
                should_emit = self.attached
            if should_emit:
                self.emit("term.exit", ev)

    def write(self, data):
        if self.master_fd >= 0 and data:
            os.write(self.master_fd, data)

    def resize(self, cols, rows):
        if self.master_fd >= 0 and cols > 0 and rows > 0:
            fcntl.ioctl(self.master_fd, termios.TIOCSWINSZ, struct.pack("HHHH", rows, cols, 0, 0))
            if self.proc and self.proc.poll() is None:
                try:
                    os.killpg(self.proc.pid, signal.SIGWINCH)
                except OSError:
                    pass

    def close(self):
        if self.proc and self.proc.poll() is None:
            try:
                os.killpg(self.proc.pid, signal.SIGHUP)
            except OSError:
                pass
            def _kill():
                time.sleep(1.5)
                if self.proc.poll() is None:
                    try:
                        os.killpg(self.proc.pid, signal.SIGKILL)
                    except OSError:
                        pass
            threading.Thread(target=_kill, daemon=True).start()

    def attach(self, from_off):
        with self.lock:
            self.attached = True
            start = max(from_off, self.base)
            chunk = bytes(self.buf[start - self.base:]) if start < self.end else b""
            exit_info = self.exit_info
        if chunk:
            self.emit("term.out", {
                "term": self.id,
                "at": start,
                "data": base64.b64encode(chunk).decode("ascii"),
            })
        if exit_info is not None:
            self.emit("term.exit", exit_info)

    def state(self):
        with self.lock:
            st = dict(self.params)
            st["term"] = self.id
            st["started"] = self.started
            st["base"] = self.base
            st["end"] = self.end
            if self.exit_info is not None:
                st["exit"] = self.exit_info
            return st


class Agent:
    def __init__(self, cfg_path, cfg):
        self.cfg_path = cfg_path
        self.cfg = cfg
        self.home = os.path.expanduser("~")
        self.shell_on = bool(cfg.get("shell", True))
        self.roots = list(cfg.get("roots") or [])
        self.ws = None
        self.lock = threading.Lock()
        self.commit_locks = [threading.Lock() for _ in range(64)]
        self.runs = {}
        self.terms = {}
        self.parts = {}

    def emit(self, event, params):
        ws = self.ws
        if ws is not None:
            try:
                ws.send_json({"event": event, "params": params})
            except Exception:
                pass

    def resolve_path(self, raw, scope=None, write=False):
        if not raw:
            p = self.home
        elif raw == "~" or raw.startswith("~/"):
            p = os.path.expanduser(raw)
        elif not os.path.isabs(raw):
            p = os.path.join(self.home, raw)
        else:
            p = raw
        p = os.path.normpath(p)
        allowed = list(self.roots)
        if scope:
            allowed = list(scope) if not allowed else [r for r in scope if any(self._within(r, ar) for ar in allowed)]
        if allowed:
            rp = os.path.realpath(p) if os.path.exists(p) else os.path.join(os.path.realpath(os.path.dirname(p)), os.path.basename(p))
            if not any(self._within(rp, os.path.realpath(r)) for r in allowed):
                raise WireError("denied", f"path outside allowed roots: {p}")
        return p

    @staticmethod
    def _within(path, root):
        try:
            return os.path.commonpath([path, root]) == root
        except ValueError:
            return False

    def _entry_type(self, st):
        m = st.st_mode
        if stat.S_ISDIR(m):
            return "dir"
        if stat.S_ISREG(m):
            return "file"
        if stat.S_ISLNK(m):
            return "link"
        return "other"

    def handle_stat(self, params):
        p = self.resolve_path(params.get("path", ""), params.get("scope"))
        try:
            st = os.stat(p)
        except OSError as exc:
            raise map_os_error(exc)
        out = {
            "size": st.st_size,
            "mtime": int(st.st_mtime * 1000),
            "type": self._entry_type(st),
        }
        head = int(params.get("head") or 0)
        if head > 0 and stat.S_ISREG(st.st_mode):
            try:
                with open(p, "rb") as f:
                    out["head"] = hashlib.sha256(f.read(head)).hexdigest()
            except OSError as exc:
                raise map_os_error(exc)
        return out

    def handle_list(self, params, browser=False):
        p = self.resolve_path(params.get("path", ""), params.get("scope"))
        try:
            entries = []
            with os.scandir(p) as it:
                for de in it:
                    try:
                        st = de.stat(follow_symlinks=False)
                        typ = self._entry_type(st)
                        if typ == "link":
                            try:
                                if os.path.isdir(de.path):
                                    typ = "dir"
                            except OSError:
                                pass
                        entries.append({
                            "name": de.name,
                            "size": st.st_size,
                            "mtime": int(st.st_mtime * 1000),
                            "type": typ,
                        })
                    except OSError:
                        continue
            entries.sort(key=lambda e: e["name"].lower())
        except OSError as exc:
            raise map_os_error(exc)
        if browser:
            return {"entries": entries, "open": True}
        return {"entries": entries}

    def handle_read(self, params):
        p = self.resolve_path(params.get("path", ""), params.get("scope"))
        off = max(0, int(params.get("offset") or 0))
        length = int(params.get("length") or MAX_READ)
        if length <= 0 or length > MAX_READ:
            length = MAX_READ
        try:
            with open(p, "rb") as f:
                if off:
                    f.seek(off)
                data = f.read(length)
        except OSError as exc:
            raise map_os_error(exc)
        return {"data": base64.b64encode(data).decode("ascii")}

    def handle_commit(self, params):
        p = self.resolve_path(params.get("path", ""), params.get("scope"), write=True)
        raw = base64.b64decode(params.get("data") or "")
        if len(raw) > MAX_READ:
            raise WireError("failed", f"single-file tools support up to {MAX_READ} bytes; use ir cp")
        base = params.get("base") or ""
        changed_msg = "remote file changed; read it again before editing"
        if base != "new" and not re.fullmatch(r"[0-9a-fA-F]{64}", base):
            raise WireError("exists", changed_msg)
        parent = os.path.dirname(p)
        if base == "new":
            try:
                os.makedirs(parent, exist_ok=True)
            except OSError as exc:
                raise map_os_error(exc)
        elif not os.path.isdir(parent):
            raise WireError("exists", changed_msg)
        try:
            fd, tmp = tempfile.mkstemp(dir=parent, prefix=".ir-tool-")
        except OSError as exc:
            raise map_os_error(exc)
        try:
            with os.fdopen(fd, "wb") as f:
                f.write(raw)
            mu = self.commit_locks[hashlib.sha256(p.encode("utf-8")).digest()[0] % 64]
            with mu:
                if base == "new":
                    try:
                        os.link(tmp, p)
                    except FileExistsError:
                        raise WireError("exists", changed_msg)
                    except OSError as exc:
                        if exc.errno in (errno.EPERM, errno.EOPNOTSUPP, errno.EXDEV):
                            try:
                                out_fd = os.open(p, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o644)
                            except FileExistsError:
                                raise WireError("exists", changed_msg)
                            with os.fdopen(out_fd, "wb") as out_f:
                                out_f.write(raw)
                        else:
                            raise
                    return {}
                try:
                    st = os.lstat(p)
                except FileNotFoundError:
                    raise WireError("exists", changed_msg)
                if not stat.S_ISREG(st.st_mode) or st.st_size > MAX_READ:
                    raise WireError("exists", changed_msg)
                os.chmod(tmp, stat.S_IMODE(st.st_mode))
                h = hashlib.sha256()
                with open(p, "rb") as f:
                    h.update(f.read(MAX_READ + 1))
                if h.hexdigest() != base.lower():
                    raise WireError("exists", changed_msg)
                try:
                    now = os.lstat(p)
                except FileNotFoundError:
                    raise WireError("exists", changed_msg)
                if (
                    now.st_ino != st.st_ino
                    or now.st_dev != st.st_dev
                    or now.st_size != st.st_size
                    or now.st_mtime_ns != st.st_mtime_ns
                ):
                    raise WireError("exists", changed_msg)
                os.replace(tmp, p)
                tmp = None
        except WireError:
            raise
        except OSError as exc:
            raise map_os_error(exc)
        finally:
            if tmp:
                try:
                    os.unlink(tmp)
                except OSError:
                    pass
        return {}

    def handle_write(self, params):
        p = self.resolve_path(params.get("path", ""), params.get("scope"), write=True)
        raw = base64.b64decode(params.get("data") or "")
        want = (params.get("sha256") or "").lower()
        if want and hashlib.sha256(raw).hexdigest() != want:
            raise WireError("bad_request", "sha256 mismatch")
        if not params.get("replace") and os.path.exists(p):
            raise WireError("exists", f"file exists: {p}")
        parent = os.path.dirname(p)
        try:
            os.makedirs(parent, exist_ok=True)
            fd, tmp = tempfile.mkstemp(dir=parent, prefix=".ir-tmp-")
            try:
                with os.fdopen(fd, "wb") as f:
                    f.write(raw)
                os.replace(tmp, p)
            except Exception:
                try:
                    os.unlink(tmp)
                except OSError:
                    pass
                raise
        except OSError as exc:
            raise map_os_error(exc)
        return {}

    def handle_write_part(self, params):
        p = self.resolve_path(params.get("path", ""), params.get("scope"), write=True)
        uid = params.get("upload") or ""
        if not re.fullmatch(r"[0-9a-fA-F]{16,64}", uid):
            raise WireError("bad_request", "invalid upload id")
        off = int(params.get("offset") or 0)
        raw = base64.b64decode(params.get("data") or "")
        part = os.path.join(os.path.dirname(p), f".ir-part-{uid}")
        try:
            os.makedirs(os.path.dirname(p), exist_ok=True)
            mode = "wb" if off == 0 else "r+b"
            with open(part, mode) as f:
                if off > 0:
                    f.seek(off)
                f.write(raw)
            self.parts[uid] = (p, part)
        except OSError as exc:
            raise map_os_error(exc)
        return {}

    def handle_write_done(self, params):
        p = self.resolve_path(params.get("path", ""), params.get("scope"), write=True)
        uid = params.get("upload") or ""
        info = self.parts.pop(uid, None)
        part = info[1] if info else os.path.join(os.path.dirname(p), f".ir-part-{uid}")
        if not os.path.exists(part):
            raise WireError("not_found", "upload part not found")
        try:
            want = (params.get("sha256") or "").lower()
            if want:
                h = hashlib.sha256()
                with open(part, "rb") as f:
                    for chunk in iter(lambda: f.read(65536), b""):
                        h.update(chunk)
                if h.hexdigest() != want:
                    os.unlink(part)
                    raise WireError("bad_request", "sha256 mismatch")
            if not params.get("replace") and os.path.exists(p):
                os.unlink(part)
                raise WireError("exists", f"file exists: {p}")
            os.replace(part, p)
        except WireError:
            raise
        except OSError as exc:
            raise map_os_error(exc)
        return {}

    def handle_write_drop(self, params):
        uid = params.get("upload") or ""
        info = self.parts.pop(uid, None)
        if info:
            try:
                os.unlink(info[1])
            except OSError:
                pass
        return {}

    def handle_mkdir(self, params):
        p = self.resolve_path(params.get("path", ""), params.get("scope"), write=True)
        try:
            os.makedirs(p, exist_ok=True)
        except OSError as exc:
            raise map_os_error(exc)
        return {}

    def handle_run(self, params):
        if not self.shell_on:
            raise WireError("denied", "shell execution disabled on this computer")
        rid = params.get("run") or ""
        line = params.get("line") or ""
        cwd = self.resolve_path(params.get("cwd") or self.home)
        env = restore_env(params.get("env"))
        try:
            proc = subprocess.Popen(
                ["/bin/sh", "-c", line],
                cwd=cwd,
                env=env,
                stdout=subprocess.PIPE,
                stderr=subprocess.PIPE,
                preexec_fn=os.setsid,
            )
        except OSError as exc:
            self.emit("run.exit", {"run": rid, "code": 127, "error": str(exc)})
            return {}
        with self.lock:
            self.runs[rid] = proc

        def _stream(pipe, is_err):
            try:
                while True:
                    chunk = pipe.read(8192)
                    if not chunk:
                        break
                    self.emit("run.out", {
                        "run": rid,
                        "data": chunk.decode("utf-8", errors="replace"),
                        "err": is_err,
                    })
            finally:
                pipe.close()

        def _wait():
            t1 = threading.Thread(target=_stream, args=(proc.stdout, False), daemon=True)
            t2 = threading.Thread(target=_stream, args=(proc.stderr, True), daemon=True)
            t1.start()
            t2.start()
            t1.join()
            t2.join()
            rc = proc.wait()
            with self.lock:
                self.runs.pop(rid, None)
            ev = {"run": rid}
            if rc < 0:
                sig = -rc
                try:
                    ev["signal"] = signal.Signals(sig).name.removeprefix("SIG")
                except Exception:
                    ev["signal"] = str(sig)
            else:
                ev["code"] = rc
            self.emit("run.exit", ev)

        threading.Thread(target=_wait, daemon=True).start()
        return {}

    def handle_run_stop(self, params):
        rid = params.get("run") or ""
        with self.lock:
            proc = self.runs.get(rid)
        if proc and proc.poll() is None:
            try:
                os.killpg(proc.pid, signal.SIGTERM)
            except OSError:
                pass
        return {}

    def _prune_terms(self):
        now = time.time()
        with self.lock:
            stale = [k for k, t in self.terms.items() if t.exited_at and now - t.exited_at > TERM_EXITED_TTL]
            for k in stale:
                self.terms.pop(k, None)

    def handle_term_open(self, params):
        if not self.shell_on:
            raise WireError("denied", "shell execution disabled on this computer")
        self._prune_terms()
        tid = params.get("term") or ""
        if not tid:
            raise WireError("bad_request", "missing term id")
        params = dict(params)
        params["cwd"] = self.resolve_path(params.get("cwd") or self.home)
        term = PtyTerm(tid, params, self.emit)
        term.attached = True
        term.start()
        with self.lock:
            self.terms[tid] = term
        return {}

    def handle_term_in(self, params):
        tid = params.get("term") or ""
        data = base64.b64decode(params.get("data") or "")
        with self.lock:
            term = self.terms.get(tid)
        if not term:
            raise WireError("not_found", f"no such term: {tid}")
        term.write(data)
        return {}

    def handle_term_resize(self, params):
        tid = params.get("term") or ""
        with self.lock:
            term = self.terms.get(tid)
        if not term:
            raise WireError("not_found", f"no such term: {tid}")
        term.resize(int(params.get("cols") or 0), int(params.get("rows") or 0))
        return {}

    def handle_term_close(self, params):
        tid = params.get("term") or ""
        with self.lock:
            term = self.terms.get(tid)
        if term:
            term.close()
        return {}

    def handle_term_list(self):
        self._prune_terms()
        with self.lock:
            terms = [t.state() for t in self.terms.values()]
        return {"terms": terms}

    def handle_term_attach(self, params):
        tid = params.get("term") or ""
        from_off = max(0, int(params.get("from") or 0))
        with self.lock:
            term = self.terms.get(tid)
        if not term:
            raise WireError("not_found", f"no such term: {tid}")
        term.attach(from_off)
        return {}

    def handle_grant(self, params):
        if "shell" in params and params["shell"] is not None:
            self.shell_on = bool(params["shell"])
        if params.get("only"):
            self.roots = list(params.get("roots") or [])
        elif params.get("roots"):
            for r in params["roots"]:
                if r not in self.roots:
                    self.roots.append(r)
        self.cfg["shell"] = self.shell_on
        self.cfg["roots"] = self.roots
        if self.cfg_path:
            try:
                tmp = self.cfg_path + ".tmp"
                with open(tmp, "w", encoding="utf-8") as f:
                    json.dump(self.cfg, f)
                os.chmod(tmp, 0o600)
                os.replace(tmp, self.cfg_path)
            except OSError:
                pass
        return {"shell": self.shell_on, "roots": self.roots}

    def dispatch(self, method, params):
        if method in ("fs.stat", "fs.stat.browser"):
            return self.handle_stat(params)
        if method == "fs.list":
            return self.handle_list(params, browser=False)
        if method == "fs.list.browser":
            return self.handle_list(params, browser=True)
        if method in ("fs.read", "fs.read.browser"):
            return self.handle_read(params)
        if method == "fs.commit":
            return self.handle_commit(params)
        if method == "fs.write":
            return self.handle_write(params)
        if method == "fs.write.part":
            return self.handle_write_part(params)
        if method == "fs.write.done":
            return self.handle_write_done(params)
        if method == "fs.write.drop":
            return self.handle_write_drop(params)
        if method == "fs.mkdir":
            return self.handle_mkdir(params)
        if method == "run":
            return self.handle_run(params)
        if method == "run.stop":
            return self.handle_run_stop(params)
        if method == "term.open":
            return self.handle_term_open(params)
        if method == "term.in":
            return self.handle_term_in(params)
        if method == "term.resize":
            return self.handle_term_resize(params)
        if method == "term.close":
            return self.handle_term_close(params)
        if method == "term.list":
            return self.handle_term_list()
        if method == "term.attach":
            return self.handle_term_attach(params)
        if method == "grant":
            return self.handle_grant(params)
        raise WireError("unsupported", f"unsupported method: {method}")

    def session(self):
        origin = self.cfg["url"].rstrip("/")
        ws_url = re.sub(r"^http", "ws", origin, count=1) + "/v1/internal/exec"
        ws = WSClient(ws_url, self.cfg["token"])
        ws.connect()
        self.ws = ws
        try:
            ws.send_json({
                "id": 1,
                "method": "hello",
                "params": {
                    "protocol": 1,
                    "program": "ir-script 1",
                    "os": norm_os(),
                    "arch": norm_arch(),
                    "home": self.home,
                    "sep": os.sep,
                    "scratch": state_dir(),
                    "env": scrub_env(),
                    "agents": [],
                    "holds": [],
                    "shell": self.shell_on,
                    "roots": self.roots,
                    "caps": ["run", "term", "grant", "grant.only", "fs.write.part", "fs.write.scope"],
                },
            })
            # Wait for hello reply and then serve incoming RPC frames.
            while True:
                frame = ws.recv_json()
                method = frame.get("method")
                if not method:
                    continue
                req_id = frame.get("id")
                params = frame.get("params") or {}
                threading.Thread(target=self._serve_req, args=(ws, req_id, method, params), daemon=True).start()
        finally:
            self.ws = None
            ws.close()

    def _serve_req(self, ws, req_id, method, params):
        try:
            res = self.dispatch(method, params)
            ws.send_json({"id": req_id, "result": res})
        except WireError as exc:
            ws.send_json({"id": req_id, "error": {"code": exc.code, "message": exc.message}})
        except Exception as exc:
            ws.send_json({"id": req_id, "error": {"code": "failed", "message": str(exc)}})

    def run_forever(self):
        wait = 1.0
        while True:
            t0 = time.time()
            try:
                self.session()
            except WSRefused:
                sys.stderr.write("iridium-connect: token revoked, exiting\n")
                return 0
            except Exception as exc:
                sys.stderr.write(f"iridium-connect: {exc}; retry in {wait:.0f}s\n")
            if time.time() - t0 > 60:
                wait = 1.0
            time.sleep(wait)
            wait = min(wait * 2, 30.0)


def http_json(url, payload=None):
    data = json.dumps(payload).encode("utf-8") if payload is not None else None
    headers = {"User-Agent": "iridium-connect/1"}
    if data is not None:
        headers["Content-Type"] = "application/json"
    req = urllib.request.Request(url, data=data, headers=headers, method="POST" if data is not None else "GET")
    try:
        with urllib.request.urlopen(req, timeout=15) as resp:
            return resp.status, json.loads(resp.read().decode("utf-8"))
    except urllib.error.HTTPError as exc:
        body = exc.read().decode("utf-8", errors="replace")
        try:
            return exc.code, json.loads(body)
        except Exception:
            return exc.code, {"message": body}


def cmd_pair(origin, code, name=None, shell=True):
    origin = origin.rstrip("/")
    base_name = re.sub(r"[^A-Za-z0-9_-]", "", (name or "").strip())[:12] or default_name()
    chosen = base_name
    req_id = None
    for i in range(10):
        candidate = chosen if i == 0 else f"{base_name[:9]}-{i + 1}"
        status, body = http_json(origin + "/v1/internal/pair", {
            "name": candidate,
            "os": norm_os(),
            "arch": norm_arch(),
            "program": "ir-script 1",
            "shell": bool(shell),
            "joinCode": code,
        })
        if status == 200 and body.get("request"):
            req_id = body["request"]
            chosen = candidate
            break
        if status == 409 and body.get("code") == "name_taken":
            continue
        raise SystemExit(f"配对失败 ({status}): {body.get('message') or body}")
    if not req_id:
        raise SystemExit("配对失败：名字已被占用")
    deadline = time.time() + 30
    token = ""
    while time.time() < deadline:
        status, body = http_json(f"{origin}/v1/internal/pair/{req_id}")
        if status == 200 and body.get("status") == "allowed" and body.get("token"):
            token = body["token"]
            break
        if status != 200 or body.get("status") in ("denied", "expired"):
            raise SystemExit(f"配对未完成: {body}")
        time.sleep(0.3)
    if not token:
        raise SystemExit("配对超时")
    key = hashlib.sha256(origin.encode("utf-8")).hexdigest()[:12]
    cfg_path = os.path.join(state_dir(), f"{key}.json")
    cfg = {"url": origin, "token": token, "name": chosen, "shell": bool(shell), "roots": []}
    with open(cfg_path, "w", encoding="utf-8") as f:
        json.dump(cfg, f)
    os.chmod(cfg_path, 0o600)
    print(cfg_path)


def main():
    if len(sys.argv) < 2:
        raise SystemExit("usage: agent.py pair <origin> <code> [--no-shell] [--name <name>] | agent.py run <cfg.json>")
    cmd = sys.argv[1]
    if cmd == "pair":
        if len(sys.argv) < 4:
            raise SystemExit("usage: agent.py pair <origin> <code> [--no-shell] [--name <name>]")
        name = None
        shell = True
        i = 4
        while i < len(sys.argv):
            arg = sys.argv[i]
            if arg == "--no-shell":
                shell = False
            elif arg == "--shell":
                shell = True
            elif arg == "--name" and i + 1 < len(sys.argv):
                i += 1
                name = sys.argv[i]
            elif arg.startswith("--name="):
                name = arg.split("=", 1)[1]
            elif name is None:
                name = arg
            i += 1
        cmd_pair(sys.argv[2], sys.argv[3], name=name, shell=shell)
        return
    if cmd == "run":
        if len(sys.argv) < 3:
            raise SystemExit("usage: agent.py run <cfg.json>")
        cfg_path = sys.argv[2]
        with open(cfg_path, "r", encoding="utf-8") as f:
            cfg = json.load(f)
        raise SystemExit(Agent(cfg_path, cfg).run_forever())
    raise SystemExit(f"unknown command: {cmd}")


if __name__ == "__main__":
    main()
