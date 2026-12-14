# Connects this Windows personal computer to Iridium using a native PowerShell + C# script
# (.NET ClientWebSocket + kernel32 ConPTY interactive terminal, files, fs.commit, cmd/PowerShell runs)
# locked to the issuing user. Automatically stops legacy `iridium.exe computer` processes/tasks.
# ASCII only (irm and PowerShell 5.1 may read scripts using any system code page).
#
# Usage:
#   powershell -c "& ([scriptblock]::Create((irm '<origin>/connect.ps1'))) '<origin>' '<code>' [--no-service] [--no-shell] [--name '<name>']"
param(
  [string]$Origin = '{{ORIGIN}}',
  [string]$Code = '',
  [string]$Mode = 'install',
  [string]$ConfigPath = '',
  [switch]$NoService,
  [switch]$NoShell,
  [string]$Name = '',
  [Parameter(ValueFromRemainingArguments = $true)]
  [string[]]$ExtraArgs
)
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
try {
  [Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12
} catch {}

if ($Mode -ne 'run') {
  $flagTokens = @()
  if ($Mode -and $Mode -ne 'install') {
    $flagTokens += $Mode
    $Mode = 'install'
    if ($ConfigPath) {
      $flagTokens += $ConfigPath
      $ConfigPath = ''
    }
  }
  if ($ExtraArgs) { $flagTokens += $ExtraArgs }
  for ($fi = 0; $fi -lt $flagTokens.Count; $fi++) {
    $tok = $flagTokens[$fi]
    if ($tok -eq '--no-service' -or $tok -eq '--foreground' -or $tok -eq '-NoService') { $NoService = $true }
    elseif ($tok -eq '--service') { $NoService = $false }
    elseif ($tok -eq '--no-shell' -or $tok -eq '-NoShell') { $NoShell = $true }
    elseif ($tok -eq '--shell') { $NoShell = $false }
    elseif ($tok -eq '--name' -and ($fi + 1) -lt $flagTokens.Count) { $fi++; $Name = $flagTokens[$fi] }
    elseif ($tok -like '--name=*') { $Name = $tok.Substring(7) }
  }
}

$UserAgent = 'iridium-connect/1'

function Get-StateDir {
  $d = Join-Path $env:LOCALAPPDATA 'iridium-connect'
  New-Item -ItemType Directory -Force -Path $d | Out-Null
  return $d
}

function Get-ShortHash([string]$Text) {
  $sha = [System.Security.Cryptography.SHA256]::Create()
  try {
    $bytes = $sha.ComputeHash([System.Text.Encoding]::UTF8.GetBytes($Text))
    return ([System.BitConverter]::ToString($bytes) -replace '-', '').ToLowerInvariant().Substring(0, 12)
  } finally {
    $sha.Dispose()
  }
}

function Escape-Xml([string]$Text) {
  if ($null -eq $Text) { return '' }
  return [System.Security.SecurityElement]::Escape($Text)
}

function Stop-LegacyIr {
  try {
    Get-ScheduledTask -ErrorAction SilentlyContinue | Where-Object { $_.TaskName -match '^Iridium(Computer|Join)' } | ForEach-Object {
      Stop-ScheduledTask -TaskName $_.TaskName -ErrorAction SilentlyContinue
      Unregister-ScheduledTask -TaskName $_.TaskName -Confirm:$false -ErrorAction SilentlyContinue
    }
  } catch {}
  try {
    Get-CimInstance Win32_Process -ErrorAction SilentlyContinue | Where-Object {
      $_.CommandLine -and (
        $_.CommandLine -match '(?i)(^|[\s\\/"])iridium(\.exe)?[\s"]+computer(\s|$)' -or
        $_.CommandLine -match '(?i)(^|[\s\\/"])ir(\.exe)?[\s"]+computer(\s|$)' -or
        $_.CommandLine -match '(?i)(^|[\s\\/"])iridium(\.exe)?[\s"]+join(\s|$)' -or
        $_.CommandLine -match '(?i)(^|[\s\\/"])ir(\.exe)?[\s"]+join(\s|$)'
      )
    } | ForEach-Object {
      Stop-Process -Id $_.ProcessId -Force -ErrorAction SilentlyContinue
    }
  } catch {}
}

function Stop-PriorConnect([string]$Key, [bool]$DeleteTask) {
  $taskName = "IridiumConnect-$Key"
  try { & schtasks.exe /End /TN $taskName 2>$null | Out-Null } catch {}
  if ($DeleteTask) {
    try { & schtasks.exe /Delete /TN $taskName /F 2>$null | Out-Null } catch {}
  }
  try {
    $pat = [Regex]::Escape("$Key.json")
    Get-CimInstance Win32_Process -ErrorAction SilentlyContinue | Where-Object {
      $_.ProcessId -ne $PID -and $_.CommandLine -and
      $_.CommandLine -match '(?i)iridium-connect' -and
      $_.CommandLine -match $pat
    } | ForEach-Object {
      Stop-Process -Id $_.ProcessId -Force -ErrorAction SilentlyContinue
    }
  } catch {}
}

$AgentSource = @'
using System;
using System.Collections;
using System.Collections.Generic;
using System.Diagnostics;
using System.Globalization;
using System.IO;
using System.Net.WebSockets;
using System.Runtime.InteropServices;
using System.Security.Cryptography;
using System.Text;
using System.Threading;
using System.Threading.Tasks;
using Microsoft.Win32.SafeHandles;

public static class IrJson {
    public static object Parse(string s) {
        if (s == null) return null;
        int i = 0;
        object v = ParseVal(s, ref i);
        return v;
    }

    static void SkipWs(string s, ref int i) {
        while (i < s.Length) {
            char c = s[i];
            if (c == ' ' || c == '\t' || c == '\r' || c == '\n') i++;
            else break;
        }
    }

    static object ParseVal(string s, ref int i) {
        SkipWs(s, ref i);
        if (i >= s.Length) throw new FormatException("unexpected end of json");
        char c = s[i];
        if (c == '{') return ParseObj(s, ref i);
        if (c == '[') return ParseArr(s, ref i);
        if (c == '"') return ParseStr(s, ref i);
        if (c == 't') { Expect(s, ref i, "true"); return true; }
        if (c == 'f') { Expect(s, ref i, "false"); return false; }
        if (c == 'n') { Expect(s, ref i, "null"); return null; }
        if (c == '-' || (c >= '0' && c <= '9')) return ParseNum(s, ref i);
        throw new FormatException("invalid json char at " + i);
    }

    static void Expect(string s, ref int i, string lit) {
        if (i + lit.Length > s.Length || string.CompareOrdinal(s, i, lit, 0, lit.Length) != 0)
            throw new FormatException("expected " + lit);
        i += lit.Length;
    }

    static Dictionary<string, object> ParseObj(string s, ref int i) {
        var d = new Dictionary<string, object>(StringComparer.Ordinal);
        i++; // '{'
        SkipWs(s, ref i);
        if (i < s.Length && s[i] == '}') { i++; return d; }
        while (true) {
            SkipWs(s, ref i);
            string k = ParseStr(s, ref i);
            SkipWs(s, ref i);
            if (i >= s.Length || s[i] != ':') throw new FormatException("expected ':'");
            i++;
            object v = ParseVal(s, ref i);
            d[k] = v;
            SkipWs(s, ref i);
            if (i >= s.Length) throw new FormatException("unterminated object");
            if (s[i] == '}') { i++; return d; }
            if (s[i] != ',') throw new FormatException("expected ',' or '}'");
            i++;
        }
    }

    static List<object> ParseArr(string s, ref int i) {
        var list = new List<object>();
        i++; // '['
        SkipWs(s, ref i);
        if (i < s.Length && s[i] == ']') { i++; return list; }
        while (true) {
            list.Add(ParseVal(s, ref i));
            SkipWs(s, ref i);
            if (i >= s.Length) throw new FormatException("unterminated array");
            if (s[i] == ']') { i++; return list; }
            if (s[i] != ',') throw new FormatException("expected ',' or ']'");
            i++;
        }
    }

    static string ParseStr(string s, ref int i) {
        if (i >= s.Length || s[i] != '"') throw new FormatException("expected string");
        i++;
        var sb = new StringBuilder();
        while (i < s.Length) {
            char c = s[i++];
            if (c == '"') return sb.ToString();
            if (c != '\\') { sb.Append(c); continue; }
            if (i >= s.Length) throw new FormatException("unterminated escape");
            char e = s[i++];
            switch (e) {
                case '"': sb.Append('"'); break;
                case '\\': sb.Append('\\'); break;
                case '/': sb.Append('/'); break;
                case 'b': sb.Append('\b'); break;
                case 'f': sb.Append('\f'); break;
                case 'n': sb.Append('\n'); break;
                case 'r': sb.Append('\r'); break;
                case 't': sb.Append('\t'); break;
                case 'u':
                    if (i + 4 > s.Length) throw new FormatException("short unicode escape");
                    int code = Convert.ToInt32(s.Substring(i, 4), 16);
                    i += 4;
                    sb.Append((char)code);
                    break;
                default:
                    throw new FormatException("invalid escape: \\" + e);
            }
        }
        throw new FormatException("unterminated string");
    }

    static object ParseNum(string s, ref int i) {
        int start = i;
        bool isFloat = false;
        if (s[i] == '-') i++;
        while (i < s.Length && s[i] >= '0' && s[i] <= '9') i++;
        if (i < s.Length && s[i] == '.') {
            isFloat = true;
            i++;
            while (i < s.Length && s[i] >= '0' && s[i] <= '9') i++;
        }
        if (i < s.Length && (s[i] == 'e' || s[i] == 'E')) {
            isFloat = true;
            i++;
            if (i < s.Length && (s[i] == '+' || s[i] == '-')) i++;
            while (i < s.Length && s[i] >= '0' && s[i] <= '9') i++;
        }
        string tok = s.Substring(start, i - start);
        if (!isFloat) {
            long lv;
            if (long.TryParse(tok, NumberStyles.Integer, CultureInfo.InvariantCulture, out lv)) return lv;
        }
        double dv;
        if (double.TryParse(tok, NumberStyles.Float, CultureInfo.InvariantCulture, out dv)) return dv;
        throw new FormatException("invalid number: " + tok);
    }

    public static string Stringify(object v) {
        var sb = new StringBuilder();
        WriteVal(sb, v);
        return sb.ToString();
    }

    static void WriteVal(StringBuilder sb, object v) {
        if (v == null) { sb.Append("null"); return; }
        if (v is bool) { sb.Append((bool)v ? "true" : "false"); return; }
        if (v is string) { WriteStr(sb, (string)v); return; }
        if (v is int || v is long || v is short || v is byte || v is sbyte || v is ushort || v is uint) {
            sb.Append(Convert.ToInt64(v, CultureInfo.InvariantCulture).ToString(CultureInfo.InvariantCulture));
            return;
        }
        if (v is ulong) {
            sb.Append(((ulong)v).ToString(CultureInfo.InvariantCulture));
            return;
        }
        if (v is double || v is float || v is decimal) {
            sb.Append(Convert.ToDouble(v, CultureInfo.InvariantCulture).ToString("R", CultureInfo.InvariantCulture));
            return;
        }
        var dict = v as IDictionary;
        if (dict != null) {
            sb.Append('{');
            bool first = true;
            foreach (DictionaryEntry de in dict) {
                if (!first) sb.Append(',');
                first = false;
                WriteStr(sb, Convert.ToString(de.Key, CultureInfo.InvariantCulture));
                sb.Append(':');
                WriteVal(sb, de.Value);
            }
            sb.Append('}');
            return;
        }
        var seq = v as IEnumerable;
        if (seq != null) {
            sb.Append('[');
            bool first = true;
            foreach (object item in seq) {
                if (!first) sb.Append(',');
                first = false;
                WriteVal(sb, item);
            }
            sb.Append(']');
            return;
        }
        WriteStr(sb, Convert.ToString(v, CultureInfo.InvariantCulture));
    }

    static void WriteStr(StringBuilder sb, string s) {
        sb.Append('"');
        for (int i = 0; i < s.Length; i++) {
            char c = s[i];
            switch (c) {
                case '"': sb.Append("\\\""); break;
                case '\\': sb.Append("\\\\"); break;
                case '\b': sb.Append("\\b"); break;
                case '\f': sb.Append("\\f"); break;
                case '\n': sb.Append("\\n"); break;
                case '\r': sb.Append("\\r"); break;
                case '\t': sb.Append("\\t"); break;
                default:
                    if (c < 0x20) {
                        sb.Append("\\u");
                        sb.Append(((int)c).ToString("x4", CultureInfo.InvariantCulture));
                    } else {
                        sb.Append(c);
                    }
                    break;
            }
        }
        sb.Append('"');
    }
}

public sealed class IrConPty : IDisposable {
    const uint EXTENDED_STARTUPINFO_PRESENT = 0x00080000;
    const int PROC_THREAD_ATTRIBUTE_PSEUDOCONSOLE = 0x00020016;
    const uint INFINITE = 0xFFFFFFFF;

    [StructLayout(LayoutKind.Sequential)]
    struct COORD { public short X; public short Y; }

    [StructLayout(LayoutKind.Sequential)]
    struct SECURITY_ATTRIBUTES { public int nLength; public IntPtr lpSecurityDescriptor; public int bInheritHandle; }

    [StructLayout(LayoutKind.Sequential, CharSet = CharSet.Unicode)]
    struct STARTUPINFOEX {
        public STARTUPINFO StartupInfo;
        public IntPtr lpAttributeList;
    }

    [StructLayout(LayoutKind.Sequential, CharSet = CharSet.Unicode)]
    struct STARTUPINFO {
        public int cb; public string lpReserved; public string lpDesktop; public string lpTitle;
        public int dwX; public int dwY; public int dwXSize; public int dwYSize;
        public int dwXCountChars; public int dwYCountChars; public int dwFillAttribute;
        public int dwFlags; public short wShowWindow; public short cbReserved2;
        public IntPtr lpReserved2; public IntPtr hStdInput; public IntPtr hStdOutput; public IntPtr hStdError;
    }

    [StructLayout(LayoutKind.Sequential)]
    struct PROCESS_INFORMATION { public IntPtr hProcess; public IntPtr hThread; public int dwProcessId; public int dwThreadId; }

    [DllImport("kernel32.dll", SetLastError = true)]
    static extern bool CreatePipe(out SafeFileHandle hReadPipe, out SafeFileHandle hWritePipe, ref SECURITY_ATTRIBUTES lpPipeAttributes, int nSize);

    [DllImport("kernel32.dll", SetLastError = true)]
    static extern int CreatePseudoConsole(COORD size, SafeFileHandle hInput, SafeFileHandle hOutput, uint dwFlags, out IntPtr phPC);

    [DllImport("kernel32.dll", SetLastError = true)]
    static extern int ResizePseudoConsole(IntPtr hPC, COORD size);

    [DllImport("kernel32.dll", SetLastError = true)]
    static extern void ClosePseudoConsole(IntPtr hPC);

    [DllImport("kernel32.dll", SetLastError = true)]
    static extern bool InitializeProcThreadAttributeList(IntPtr lpAttributeList, int dwAttributeCount, int dwFlags, ref IntPtr lpSize);

    [DllImport("kernel32.dll", SetLastError = true)]
    static extern bool UpdateProcThreadAttribute(IntPtr lpAttributeList, uint dwFlags, IntPtr Attribute, IntPtr lpValue, IntPtr cbSize, IntPtr lpPreviousValue, IntPtr lpReturnSize);

    [DllImport("kernel32.dll", SetLastError = true)]
    static extern void DeleteProcThreadAttributeList(IntPtr lpAttributeList);

    [DllImport("kernel32.dll", SetLastError = true, CharSet = CharSet.Unicode)]
    static extern bool CreateProcessW(string lpApplicationName, StringBuilder lpCommandLine, IntPtr lpProcessAttributes, IntPtr lpThreadAttributes, bool bInheritHandles, uint dwCreationFlags, IntPtr lpEnvironment, string lpCurrentDirectory, ref STARTUPINFOEX lpStartupInfo, out PROCESS_INFORMATION lpProcessInformation);

    [DllImport("kernel32.dll", SetLastError = true)]
    static extern uint WaitForSingleObject(IntPtr hHandle, uint dwMilliseconds);

    [DllImport("kernel32.dll", SetLastError = true)]
    static extern bool GetExitCodeProcess(IntPtr hProcess, out int lpExitCode);

    [DllImport("kernel32.dll", SetLastError = true)]
    static extern bool TerminateProcess(IntPtr hProcess, uint uExitCode);

    [DllImport("kernel32.dll", SetLastError = true)]
    static extern bool CloseHandle(IntPtr hObject);

    IntPtr _hpc;
    IntPtr _hProcess;
    IntPtr _hThread;
    SafeFileHandle _inWrite;
    SafeFileHandle _outRead;
    public FileStream InputStream { get; private set; }
    public FileStream OutputStream { get; private set; }

    public static IrConPty Start(string commandLine, string cwd, short cols, short rows) {
        var p = new IrConPty();
        var sa = new SECURITY_ATTRIBUTES { nLength = Marshal.SizeOf(typeof(SECURITY_ATTRIBUTES)), bInheritHandle = 1 };
        SafeFileHandle inRead, outWrite;
        if (!CreatePipe(out inRead, out p._inWrite, ref sa, 0)) throw new IOException("CreatePipe(in) failed");
        if (!CreatePipe(out p._outRead, out outWrite, ref sa, 0)) throw new IOException("CreatePipe(out) failed");
        int hr = CreatePseudoConsole(new COORD { X = cols, Y = rows }, inRead, outWrite, 0, out p._hpc);
        inRead.Dispose();
        outWrite.Dispose();
        if (hr != 0) throw new IOException("CreatePseudoConsole failed: 0x" + hr.ToString("X"));

        IntPtr lpSize = IntPtr.Zero;
        InitializeProcThreadAttributeList(IntPtr.Zero, 1, 0, ref lpSize);
        IntPtr attrList = Marshal.AllocHGlobal(lpSize);
        try {
            if (!InitializeProcThreadAttributeList(attrList, 1, 0, ref lpSize)) throw new IOException("InitializeProcThreadAttributeList failed");
            if (!UpdateProcThreadAttribute(attrList, 0, (IntPtr)PROC_THREAD_ATTRIBUTE_PSEUDOCONSOLE, p._hpc, (IntPtr)IntPtr.Size, IntPtr.Zero, IntPtr.Zero))
                throw new IOException("UpdateProcThreadAttribute failed");
            var si = new STARTUPINFOEX();
            si.StartupInfo.cb = Marshal.SizeOf(typeof(STARTUPINFOEX));
            si.lpAttributeList = attrList;
            PROCESS_INFORMATION pi;
            var cmd = new StringBuilder(commandLine);
            if (!CreateProcessW(null, cmd, IntPtr.Zero, IntPtr.Zero, false, EXTENDED_STARTUPINFO_PRESENT, IntPtr.Zero, cwd, ref si, out pi))
                throw new IOException("CreateProcessW failed: " + Marshal.GetLastWin32Error());
            p._hProcess = pi.hProcess;
            p._hThread = pi.hThread;
            p.InputStream = new FileStream(p._inWrite, FileAccess.Write, 4096, false);
            p.OutputStream = new FileStream(p._outRead, FileAccess.Read, 16384, false);
            return p;
        } finally {
            DeleteProcThreadAttributeList(attrList);
            Marshal.FreeHGlobal(attrList);
        }
    }

    public void Resize(short cols, short rows) {
        if (_hpc != IntPtr.Zero && cols > 0 && rows > 0) ResizePseudoConsole(_hpc, new COORD { X = cols, Y = rows });
    }

    public int WaitExit() {
        if (_hProcess == IntPtr.Zero) return 0;
        WaitForSingleObject(_hProcess, INFINITE);
        int code = 0;
        GetExitCodeProcess(_hProcess, out code);
        return code;
    }

    public void Kill() {
        if (_hProcess != IntPtr.Zero) TerminateProcess(_hProcess, 1);
        if (_hpc != IntPtr.Zero) { ClosePseudoConsole(_hpc); _hpc = IntPtr.Zero; }
    }

    public void Dispose() {
        try { if (InputStream != null) InputStream.Dispose(); } catch {}
        try { if (OutputStream != null) OutputStream.Dispose(); } catch {}
        if (_hpc != IntPtr.Zero) { ClosePseudoConsole(_hpc); _hpc = IntPtr.Zero; }
        if (_hThread != IntPtr.Zero) { CloseHandle(_hThread); _hThread = IntPtr.Zero; }
        if (_hProcess != IntPtr.Zero) { CloseHandle(_hProcess); _hProcess = IntPtr.Zero; }
    }
}

public sealed class IrConnectAgent {
    const int MaxRead = 4 * 1024 * 1024;
    const int TermRingMax = 256 * 1024;
    const long TermExitedTtlMs = 600000L;
    const string SecretPlaceholder = "(secret kept at the executor)";
    const string ChangedMsg = "remote file changed; read it again before editing";
    const uint MOVEFILE_REPLACE_EXISTING = 0x1;
    const uint MOVEFILE_WRITE_THROUGH = 0x8;
    const int ERROR_FILE_EXISTS = 80;
    const int ERROR_ALREADY_EXISTS = 183;
    static readonly DateTime UnixEpoch = new DateTime(1970, 1, 1, 0, 0, 0, DateTimeKind.Utc);
    static readonly string[] SecretSubstrs = new string[] {
        "KEY", "TOKEN", "SECRET", "PASSW", "CREDENTIAL", "COOKIE", "AUTH", "SESSION", "PRIVATE"
    };
    static readonly string[] SecretPrefixes = new string[] {
        "DEEPSEEK_", "ANTHROPIC_", "OPENAI_", "AWS_", "AZURE_", "GOOGLE_", "GH_", "GITHUB_", "NPM_", "HF_"
    };
    static readonly HashSet<string> StripEnv = new HashSet<string>(StringComparer.OrdinalIgnoreCase) {
        "IRIDIUM_SESSION", "IRIDIUM_SOCKET", "IRIDIUM_CONFIG", "IRIDIUM_URL", "IRIDIUM_TOKEN"
    };

    [DllImport("kernel32.dll", SetLastError = true, CharSet = CharSet.Unicode)]
    static extern bool MoveFileExW(string lpExistingFileName, string lpNewFileName, uint dwFlags);

    [DllImport("kernel32.dll", SetLastError = true, CharSet = CharSet.Unicode)]
    static extern bool CreateHardLinkW(string lpFileName, string lpExistingFileName, IntPtr lpSecurityAttributes);

    sealed class WireEx : Exception {
        public readonly string Code;
        public WireEx(string code, string message) : base(message) { Code = code; }
    }

    sealed class TermEntry {
        public string Id;
        public IrConPty Con;
        public Dictionary<string, object> Params;
        public long Started;
        public readonly object Lock = new object();
        public readonly List<byte> Buf = new List<byte>();
        public long Base;
        public long End;
        public Dictionary<string, object> Exit;
        public long ExitedAt;
        public bool Attached;
    }

    readonly string _cfgPath;
    readonly string _url;
    readonly string _token;
    readonly string _name;
    readonly string _home;
    readonly string _stateDir;
    bool _shellOn;
    List<string> _roots;
    readonly object _cfgLock = new object();
    readonly object _wsLock = new object();
    ClientWebSocket _ws;
    SemaphoreSlim _sendLock;
    readonly object _runsLock = new object();
    readonly Dictionary<string, Process> _runs = new Dictionary<string, Process>(StringComparer.Ordinal);
    readonly object _termsLock = new object();
    readonly Dictionary<string, TermEntry> _terms = new Dictionary<string, TermEntry>(StringComparer.Ordinal);
    readonly object _partsLock = new object();
    readonly Dictionary<string, string> _parts = new Dictionary<string, string>(StringComparer.Ordinal);
    readonly object[] _commitLocks;

    IrConnectAgent(string cfgPath, Dictionary<string, object> cfg) {
        _cfgPath = cfgPath;
        _url = GetStr(cfg, "url").TrimEnd('/');
        _token = GetStr(cfg, "token");
        _name = GetStr(cfg, "name");
        _shellOn = GetBool(cfg, "shell", true);
        _roots = GetStrList(cfg, "roots");
        _home = Environment.GetFolderPath(Environment.SpecialFolder.UserProfile);
        _stateDir = Path.GetDirectoryName(cfgPath) ?? _home;
        _commitLocks = new object[64];
        for (int i = 0; i < 64; i++) _commitLocks[i] = new object();
    }

    public static void RunLoop(string cfgPath) {
        string raw = File.ReadAllText(cfgPath, Encoding.UTF8);
        var cfg = IrJson.Parse(raw) as Dictionary<string, object>;
        if (cfg == null) throw new InvalidOperationException("invalid config json");
        var agent = new IrConnectAgent(cfgPath, cfg);
        agent.Loop();
    }

    static long NowMs() {
        return (long)(DateTime.UtcNow - UnixEpoch).TotalMilliseconds;
    }

    static long ToUnixMs(DateTime dt) {
        return (long)(dt.ToUniversalTime() - UnixEpoch).TotalMilliseconds;
    }

    static string GetStr(Dictionary<string, object> d, string key) {
        if (d == null) return "";
        object v;
        if (!d.TryGetValue(key, out v) || v == null) return "";
        return Convert.ToString(v, CultureInfo.InvariantCulture) ?? "";
    }

    static long GetLong(Dictionary<string, object> d, string key, long defVal) {
        if (d == null) return defVal;
        object v;
        if (!d.TryGetValue(key, out v) || v == null) return defVal;
        try { return Convert.ToInt64(v, CultureInfo.InvariantCulture); } catch { return defVal; }
    }

    static bool GetBool(Dictionary<string, object> d, string key, bool defVal) {
        if (d == null) return defVal;
        object v;
        if (!d.TryGetValue(key, out v) || v == null) return defVal;
        if (v is bool) return (bool)v;
        return defVal;
    }

    static bool HasKey(Dictionary<string, object> d, string key) {
        if (d == null) return false;
        object v;
        return d.TryGetValue(key, out v) && v != null;
    }

    static List<string> GetStrList(Dictionary<string, object> d, string key) {
        var res = new List<string>();
        if (d == null) return res;
        object v;
        if (!d.TryGetValue(key, out v) || v == null) return res;
        var list = v as IEnumerable;
        if (list == null || v is string) return res;
        foreach (object item in list) {
            if (item != null) {
                string s = Convert.ToString(item, CultureInfo.InvariantCulture);
                if (!string.IsNullOrEmpty(s)) res.Add(s);
            }
        }
        return res;
    }

    static string HexSha256(byte[] data, int offset, int count) {
        using (var sha = SHA256.Create()) {
            byte[] hash = sha.ComputeHash(data, offset, count);
            return BitConverter.ToString(hash).Replace("-", "").ToLowerInvariant();
        }
    }

    static string HexSha256File(string path, int limit) {
        using (var sha = SHA256.Create())
        using (var fs = new FileStream(path, FileMode.Open, FileAccess.Read, FileShare.ReadWrite)) {
            byte[] buf = new byte[65536];
            int left = limit;
            while (true) {
                int toRead = limit > 0 ? Math.Min(buf.Length, left) : buf.Length;
                if (limit > 0 && toRead <= 0) break;
                int n = fs.Read(buf, 0, toRead);
                if (n <= 0) break;
                sha.TransformBlock(buf, 0, n, null, 0);
                if (limit > 0) left -= n;
            }
            sha.TransformFinalBlock(new byte[0], 0, 0);
            return BitConverter.ToString(sha.Hash).Replace("-", "").ToLowerInvariant();
        }
    }

    static bool IsHex(string s, int minLen, int maxLen) {
        if (s == null || s.Length < minLen || s.Length > maxLen) return false;
        for (int i = 0; i < s.Length; i++) {
            char c = s[i];
            bool ok = (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F');
            if (!ok) return false;
        }
        return true;
    }

    static bool IsWithin(string fullPath, string rootPath) {
        string fp = Path.GetFullPath(fullPath).TrimEnd('\\');
        string rf = Path.GetFullPath(rootPath).TrimEnd('\\');
        if (fp.Equals(rf, StringComparison.OrdinalIgnoreCase)) return true;
        return fp.StartsWith(rf + "\\", StringComparison.OrdinalIgnoreCase);
    }

    string ResolvePath(string raw, List<string> scope) {
        string p;
        if (string.IsNullOrEmpty(raw)) {
            p = _home;
        } else if (raw == "~" || raw.StartsWith("~/") || raw.StartsWith("~\\")) {
            string tail = raw.Length > 1 ? raw.Substring(1).TrimStart('/', '\\') : "";
            p = string.IsNullOrEmpty(tail) ? _home : Path.Combine(_home, tail);
        } else if (!Path.IsPathRooted(raw)) {
            p = Path.Combine(_home, raw);
        } else {
            p = raw;
        }
        string full = Path.GetFullPath(p);
        List<string> allowed;
        lock (_cfgLock) {
            allowed = new List<string>(_roots);
        }
        if (scope != null && scope.Count > 0) {
            if (allowed.Count == 0) {
                allowed = new List<string>(scope);
            } else {
                var narrowed = new List<string>();
                for (int i = 0; i < scope.Count; i++) {
                    string s = scope[i];
                    for (int j = 0; j < allowed.Count; j++) {
                        if (IsWithin(s, allowed[j])) { narrowed.Add(s); break; }
                    }
                }
                if (narrowed.Count == 0) throw new WireEx("denied", "path outside allowed roots");
                allowed = narrowed;
            }
        }
        if (allowed.Count > 0) {
            bool ok = false;
            for (int i = 0; i < allowed.Count; i++) {
                if (IsWithin(full, allowed[i])) { ok = true; break; }
            }
            if (!ok) throw new WireEx("denied", "path outside allowed roots: " + full);
        }
        return full;
    }

    static List<string> ScrubEnv() {
        var list = new List<string>();
        foreach (DictionaryEntry de in Environment.GetEnvironmentVariables()) {
            string k = Convert.ToString(de.Key, CultureInfo.InvariantCulture);
            string v = Convert.ToString(de.Value, CultureInfo.InvariantCulture);
            if (string.IsNullOrEmpty(k) || StripEnv.Contains(k)) continue;
            string ku = k.ToUpperInvariant();
            bool secret = false;
            for (int i = 0; i < SecretSubstrs.Length; i++) {
                if (ku.IndexOf(SecretSubstrs[i], StringComparison.Ordinal) >= 0) { secret = true; break; }
            }
            if (!secret) {
                for (int i = 0; i < SecretPrefixes.Length; i++) {
                    if (ku.StartsWith(SecretPrefixes[i], StringComparison.Ordinal)) { secret = true; break; }
                }
            }
            list.Add(k + "=" + (secret ? SecretPlaceholder : v));
        }
        return list;
    }

    static void ApplyEnv(ProcessStartInfo psi, List<string> envList) {
        if (envList == null || envList.Count == 0) return;
        var cur = new Dictionary<string, string>(StringComparer.OrdinalIgnoreCase);
        foreach (DictionaryEntry de in Environment.GetEnvironmentVariables()) {
            string k = Convert.ToString(de.Key, CultureInfo.InvariantCulture);
            string v = Convert.ToString(de.Value, CultureInfo.InvariantCulture);
            if (!string.IsNullOrEmpty(k)) cur[k] = v ?? "";
        }
        psi.EnvironmentVariables.Clear();
        for (int i = 0; i < envList.Count; i++) {
            string item = envList[i];
            int eq = item.IndexOf('=');
            if (eq <= 0) continue;
            string k = item.Substring(0, eq);
            string v = item.Substring(eq + 1);
            if (v == SecretPlaceholder) {
                string real;
                if (cur.TryGetValue(k, out real)) psi.EnvironmentVariables[k] = real;
            } else {
                psi.EnvironmentVariables[k] = v;
            }
        }
    }

    static string FindPowerShell() {
        string pathEnv = Environment.GetEnvironmentVariable("PATH") ?? "";
        string[] dirs = pathEnv.Split(new char[] { ';' }, StringSplitOptions.RemoveEmptyEntries);
        for (int i = 0; i < dirs.Length; i++) {
            try {
                string cand = Path.Combine(dirs[i].Trim(), "pwsh.exe");
                if (File.Exists(cand)) return cand;
            } catch {}
        }
        return "powershell.exe";
    }

    static string BuildPowerShellCommand(string line) {
        const string prelude = "try{[Console]::OutputEncoding=New-Object Text.UTF8Encoding $false}catch{};" +
            "$OutputEncoding=New-Object Text.UTF8Encoding $false;$ProgressPreference='SilentlyContinue';" +
            "if($PSStyle){$PSStyle.OutputRendering='PlainText'}\n";
        const string coda = "\nif(-not $?){if($LASTEXITCODE){exit $LASTEXITCODE};exit 1}";
        string script = prelude + (line ?? "") + coda;
        string b64 = Convert.ToBase64String(Encoding.Unicode.GetBytes(script));
        return "&([ScriptBlock]::Create([Text.Encoding]::Unicode.GetString([Convert]::FromBase64String('" + b64 + "'))))";
    }

    void SendJson(ClientWebSocket ws, SemaphoreSlim sendLock, object obj) {
        if (ws == null || sendLock == null) return;
        byte[] buf = Encoding.UTF8.GetBytes(IrJson.Stringify(obj));
        sendLock.Wait();
        try {
            if (ws.State == WebSocketState.Open) {
                ws.SendAsync(new ArraySegment<byte>(buf), WebSocketMessageType.Text, true, CancellationToken.None).GetAwaiter().GetResult();
            }
        } catch {}
        finally {
            try { sendLock.Release(); } catch {}
        }
    }

    void Emit(string ev, object paramObj) {
        ClientWebSocket ws;
        SemaphoreSlim sendLock;
        lock (_wsLock) {
            ws = _ws;
            sendLock = _sendLock;
        }
        if (ws != null && sendLock != null) {
            var frame = new Dictionary<string, object>(StringComparer.Ordinal);
            frame["event"] = ev;
            frame["params"] = paramObj;
            SendJson(ws, sendLock, frame);
        }
    }

    static string BuildArch() {
        if (!Environment.Is64BitOperatingSystem) return "386";
        string pa = (Environment.GetEnvironmentVariable("PROCESSOR_ARCHITEW6432") ?? "") + " " +
            (Environment.GetEnvironmentVariable("PROCESSOR_ARCHITECTURE") ?? "");
        if (pa.IndexOf("ARM", StringComparison.OrdinalIgnoreCase) >= 0) return "arm64";
        return "amd64";
    }

    static bool IsAuthError(Exception ex) {
        while (ex != null) {
            if (ex.Message != null && ex.Message.IndexOf("401", StringComparison.Ordinal) >= 0) return true;
            ex = ex.InnerException;
        }
        return false;
    }

    void Loop() {
        string wsUrl = (_url.StartsWith("https://", StringComparison.OrdinalIgnoreCase)
            ? "wss://" + _url.Substring(8)
            : (_url.StartsWith("http://", StringComparison.OrdinalIgnoreCase)
                ? "ws://" + _url.Substring(7)
                : _url)) + "/v1/internal/exec";
        int waitSec = 1;
        while (true) {
            DateTime started = DateTime.UtcNow;
            try {
                RunSession(wsUrl);
            } catch (Exception ex) {
                if (IsAuthError(ex)) break;
            }
            if ((DateTime.UtcNow - started).TotalSeconds > 60.0) waitSec = 1;
            Thread.Sleep(waitSec * 1000);
            waitSec = Math.Min(waitSec * 2, 30);
        }
    }

    void RunSession(string wsUrl) {
        using (var ws = new ClientWebSocket())
        using (var sendLock = new SemaphoreSlim(1, 1)) {
            ws.Options.SetRequestHeader("Authorization", "Bearer " + _token);
            try { ws.Options.SetRequestHeader("User-Agent", "iridium-connect/1"); } catch {}
            ws.ConnectAsync(new Uri(wsUrl), CancellationToken.None).GetAwaiter().GetResult();
            lock (_wsLock) {
                _ws = ws;
                _sendLock = sendLock;
            }
            try {
                bool shellVal;
                List<string> rootsCopy;
                lock (_cfgLock) {
                    shellVal = _shellOn;
                    rootsCopy = new List<string>(_roots);
                }
                var helloParams = new Dictionary<string, object>(StringComparer.Ordinal);
                helloParams["protocol"] = 1;
                helloParams["program"] = "ir-script 1";
                helloParams["os"] = "windows";
                helloParams["arch"] = BuildArch();
                helloParams["home"] = _home;
                helloParams["sep"] = "\\";
                helloParams["scratch"] = _stateDir;
                helloParams["env"] = ScrubEnv();
                helloParams["agents"] = new List<object>();
                helloParams["holds"] = new List<object>();
                helloParams["shell"] = shellVal;
                helloParams["roots"] = rootsCopy;
                helloParams["caps"] = new List<object> {
                    "run", "run.ps", "term", "grant", "grant.only", "fs.write.part", "fs.write.scope"
                };
                var hello = new Dictionary<string, object>(StringComparer.Ordinal);
                hello["id"] = 1;
                hello["method"] = "hello";
                hello["params"] = helloParams;
                SendJson(ws, sendLock, hello);

                byte[] rxBuf = new byte[65536];
                while (ws.State == WebSocketState.Open) {
                    string text;
                    using (var ms = new MemoryStream()) {
                        WebSocketReceiveResult res;
                        do {
                            res = ws.ReceiveAsync(new ArraySegment<byte>(rxBuf), CancellationToken.None).GetAwaiter().GetResult();
                            if (res.MessageType == WebSocketMessageType.Close) return;
                            if (res.Count > 0) ms.Write(rxBuf, 0, res.Count);
                        } while (!res.EndOfMessage);
                        text = Encoding.UTF8.GetString(ms.GetBuffer(), 0, (int)ms.Length);
                    }
                    var frame = IrJson.Parse(text) as Dictionary<string, object>;
                    if (frame == null) continue;
                    string method = GetStr(frame, "method");
                    if (string.IsNullOrEmpty(method)) continue;
                    object idObj = null;
                    frame.TryGetValue("id", out idObj);
                    object rawParams = null;
                    frame.TryGetValue("params", out rawParams);
                    var pDict = rawParams as Dictionary<string, object>;
                    if (pDict == null) pDict = new Dictionary<string, object>(StringComparer.Ordinal);
                    ClientWebSocket capWs = ws;
                    SemaphoreSlim capLock = sendLock;
                    object capId = idObj;
                    string capMethod = method;
                    Dictionary<string, object> capParams = pDict;
                    Task.Run(delegate { ServeRequest(capWs, capLock, capId, capMethod, capParams); });
                }
            } finally {
                lock (_wsLock) {
                    if (ReferenceEquals(_ws, ws)) {
                        _ws = null;
                        _sendLock = null;
                    }
                }
                StopAllRuns();
            }
        }
    }

    void StopAllRuns() {
        List<Process> procs;
        lock (_runsLock) {
            procs = new List<Process>(_runs.Values);
            _runs.Clear();
        }
        for (int i = 0; i < procs.Count; i++) KillProcessTree(procs[i]);
    }

    static void KillProcessTree(Process proc) {
        if (proc == null) return;
        try {
            if (proc.HasExited) return;
            int pid = proc.Id;
            try {
                var tk = new ProcessStartInfo("taskkill.exe", "/F /T /PID " + pid.ToString(CultureInfo.InvariantCulture));
                tk.UseShellExecute = false;
                tk.CreateNoWindow = true;
                using (var p = Process.Start(tk)) {
                    if (p != null) p.WaitForExit(5000);
                }
            } catch {}
            try { if (!proc.HasExited) proc.Kill(); } catch {}
        } catch {}
    }

    void ServeRequest(ClientWebSocket ws, SemaphoreSlim sendLock, object idObj, string method, Dictionary<string, object> p) {
        try {
            object result = Dispatch(method, p);
            var reply = new Dictionary<string, object>(StringComparer.Ordinal);
            reply["id"] = idObj;
            reply["result"] = result ?? new Dictionary<string, object>(StringComparer.Ordinal);
            SendJson(ws, sendLock, reply);
        } catch (Exception ex) {
            string code = "failed";
            var wex = ex as WireEx;
            if (wex != null) {
                code = wex.Code;
            } else if (ex is FileNotFoundException || ex is DirectoryNotFoundException) {
                code = "not_found";
            } else if (ex is UnauthorizedAccessException) {
                code = "no_permission";
            } else if (ex is NotSupportedException) {
                code = "unsupported";
            } else if (ex is ArgumentException) {
                code = "bad_request";
            }
            var errObj = new Dictionary<string, object>(StringComparer.Ordinal);
            errObj["code"] = code;
            errObj["message"] = ex.Message ?? code;
            var reply = new Dictionary<string, object>(StringComparer.Ordinal);
            reply["id"] = idObj;
            reply["error"] = errObj;
            SendJson(ws, sendLock, reply);
        }
    }

    object Dispatch(string method, Dictionary<string, object> p) {
        switch (method) {
            case "fs.stat":
            case "fs.stat.browser":
                return HandleStat(p);
            case "fs.list":
                return HandleList(p, false);
            case "fs.list.browser":
                return HandleList(p, true);
            case "fs.read":
            case "fs.read.browser":
                return HandleRead(p);
            case "fs.commit":
                return HandleCommit(p);
            case "fs.write":
                return HandleWrite(p);
            case "fs.write.part":
                return HandleWritePart(p);
            case "fs.write.done":
                return HandleWriteDone(p);
            case "fs.write.drop":
                return HandleWriteDrop(p);
            case "fs.mkdir":
                return HandleMkdir(p);
            case "run":
                return HandleRun(p);
            case "run.stop":
                return HandleRunStop(p);
            case "term.open":
                return HandleTermOpen(p);
            case "term.in":
                return HandleTermIn(p);
            case "term.resize":
                return HandleTermResize(p);
            case "term.close":
                return HandleTermClose(p);
            case "term.list":
                return HandleTermList();
            case "term.attach":
                return HandleTermAttach(p);
            case "grant":
                return HandleGrant(p);
            default:
                throw new WireEx("unsupported", "unsupported: " + method);
        }
    }

    object HandleStat(Dictionary<string, object> p) {
        string fp = ResolvePath(GetStr(p, "path"), GetStrList(p, "scope"));
        bool isDir = Directory.Exists(fp);
        bool isFile = !isDir && File.Exists(fp);
        if (!isDir && !isFile) throw new WireEx("not_found", "not found: " + fp);
        var res = new Dictionary<string, object>(StringComparer.Ordinal);
        if (isDir) {
            var di = new DirectoryInfo(fp);
            res["size"] = 0L;
            res["mtime"] = ToUnixMs(di.LastWriteTimeUtc);
            res["type"] = "dir";
        } else {
            var fi = new FileInfo(fp);
            res["size"] = fi.Length;
            res["mtime"] = ToUnixMs(fi.LastWriteTimeUtc);
            res["type"] = "file";
            long head = GetLong(p, "head", 0);
            if (head > 0) {
                int take = (int)Math.Min(head, Math.Min(fi.Length, (long)MaxRead));
                byte[] hb = new byte[take];
                int got = 0;
                using (var fs = new FileStream(fp, FileMode.Open, FileAccess.Read, FileShare.ReadWrite)) {
                    while (got < take) {
                        int n = fs.Read(hb, got, take - got);
                        if (n <= 0) break;
                        got += n;
                    }
                }
                res["head"] = HexSha256(hb, 0, got);
            }
        }
        return res;
    }

    object HandleList(Dictionary<string, object> p, bool browser) {
        string fp = ResolvePath(GetStr(p, "path"), GetStrList(p, "scope"));
        if (!Directory.Exists(fp)) throw new WireEx("not_found", "not found: " + fp);
        var di = new DirectoryInfo(fp);
        FileSystemInfo[] items = di.GetFileSystemInfos();
        Array.Sort(items, delegate(FileSystemInfo a, FileSystemInfo b) {
            return StringComparer.OrdinalIgnoreCase.Compare(a.Name, b.Name);
        });
        var entries = new List<object>(items.Length);
        for (int i = 0; i < items.Length; i++) {
            FileSystemInfo it = items[i];
            bool isDir = (it.Attributes & FileAttributes.Directory) != 0;
            long sz = 0;
            if (!isDir) {
                var fi = it as FileInfo;
                if (fi != null) {
                    try { sz = fi.Length; } catch { sz = 0; }
                }
            }
            var row = new Dictionary<string, object>(StringComparer.Ordinal);
            row["name"] = it.Name;
            row["size"] = sz;
            row["mtime"] = ToUnixMs(it.LastWriteTimeUtc);
            row["type"] = isDir ? "dir" : "file";
            entries.Add(row);
        }
        var res = new Dictionary<string, object>(StringComparer.Ordinal);
        res["entries"] = entries;
        if (browser) res["open"] = true;
        return res;
    }

    object HandleRead(Dictionary<string, object> p) {
        string fp = ResolvePath(GetStr(p, "path"), GetStrList(p, "scope"));
        if (!File.Exists(fp)) throw new WireEx("not_found", "not found: " + fp);
        long off = Math.Max(0L, GetLong(p, "offset", 0L));
        long reqLen = GetLong(p, "length", MaxRead);
        int len = (reqLen > 0 && reqLen <= MaxRead) ? (int)reqLen : MaxRead;
        byte[] buf = new byte[len];
        int total = 0;
        using (var fs = new FileStream(fp, FileMode.Open, FileAccess.Read, FileShare.ReadWrite)) {
            if (off > 0) fs.Seek(off, SeekOrigin.Begin);
            while (total < len) {
                int n = fs.Read(buf, total, len - total);
                if (n <= 0) break;
                total += n;
            }
        }
        var res = new Dictionary<string, object>(StringComparer.Ordinal);
        res["data"] = total > 0 ? Convert.ToBase64String(buf, 0, total) : "";
        return res;
    }

    static void EnsureParentDir(string fp) {
        string parent = Path.GetDirectoryName(fp);
        if (!string.IsNullOrEmpty(parent) && !Directory.Exists(parent)) {
            Directory.CreateDirectory(parent);
        }
    }

    static void AtomicMoveReplace(string src, string dst) {
        if (!MoveFileExW(src, dst, MOVEFILE_REPLACE_EXISTING | MOVEFILE_WRITE_THROUGH)) {
            int err = Marshal.GetLastWin32Error();
            throw new IOException("MoveFileExW failed: " + err);
        }
    }

    object HandleCommit(Dictionary<string, object> p) {
        string fp = ResolvePath(GetStr(p, "path"), GetStrList(p, "scope"));
        byte[] data = Convert.FromBase64String(GetStr(p, "data"));
        if (data.Length > MaxRead) {
            throw new WireEx("failed", "single-file tools support up to " + MaxRead + " bytes; use ir cp");
        }
        string baseHash = GetStr(p, "base");
        bool isNew = baseHash == "new";
        if (!isNew && !IsHex(baseHash, 64, 64)) {
            throw new WireEx("exists", ChangedMsg);
        }
        string parent = Path.GetDirectoryName(fp);
        if (string.IsNullOrEmpty(parent)) throw new WireEx("bad_request", "invalid target path");
        if (isNew) {
            if (!Directory.Exists(parent)) Directory.CreateDirectory(parent);
        } else if (!Directory.Exists(parent)) {
            throw new WireEx("exists", ChangedMsg);
        }

        string tmpPath = Path.Combine(parent, ".ir-tool-" + Guid.NewGuid().ToString("N"));
        try {
            File.WriteAllBytes(tmpPath, data);
            byte[] keyHash;
            using (var sha = SHA256.Create()) {
                keyHash = sha.ComputeHash(Encoding.UTF8.GetBytes(fp.ToLowerInvariant()));
            }
            lock (_commitLocks[keyHash[0] % 64]) {
                if (isNew) {
                    if (CreateHardLinkW(fp, tmpPath, IntPtr.Zero)) {
                        return new Dictionary<string, object>(StringComparer.Ordinal);
                    }
                    int err = Marshal.GetLastWin32Error();
                    if (err == ERROR_FILE_EXISTS || err == ERROR_ALREADY_EXISTS) {
                        throw new WireEx("exists", ChangedMsg);
                    }
                    try {
                        using (var fs = new FileStream(fp, FileMode.CreateNew, FileAccess.Write, FileShare.None)) {
                            if (data.Length > 0) fs.Write(data, 0, data.Length);
                        }
                        return new Dictionary<string, object>(StringComparer.Ordinal);
                    } catch (IOException) {
                        if (File.Exists(fp) || Directory.Exists(fp)) {
                            throw new WireEx("exists", ChangedMsg);
                        }
                        throw;
                    }
                }
                if (!File.Exists(fp)) throw new WireEx("exists", ChangedMsg);
                FileAttributes attrs = File.GetAttributes(fp);
                if ((attrs & FileAttributes.Directory) != 0 || (attrs & FileAttributes.ReparsePoint) != 0) {
                    throw new WireEx("exists", ChangedMsg);
                }
                var fi = new FileInfo(fp);
                if (fi.Length > MaxRead) throw new WireEx("exists", ChangedMsg);
                string curHash = HexSha256File(fp, MaxRead + 1);
                if (!curHash.Equals(baseHash, StringComparison.OrdinalIgnoreCase)) {
                    throw new WireEx("exists", ChangedMsg);
                }
                var fi2 = new FileInfo(fp);
                if (!fi2.Exists || fi2.Length != fi.Length || fi2.LastWriteTimeUtc != fi.LastWriteTimeUtc) {
                    throw new WireEx("exists", ChangedMsg);
                }
                AtomicMoveReplace(tmpPath, fp);
                tmpPath = null;
                return new Dictionary<string, object>(StringComparer.Ordinal);
            }
        } finally {
            if (tmpPath != null) {
                try { File.Delete(tmpPath); } catch {}
            }
        }
    }

    object HandleWrite(Dictionary<string, object> p) {
        string fp = ResolvePath(GetStr(p, "path"), GetStrList(p, "scope"));
        bool replace = GetBool(p, "replace", false);
        if (!replace && (File.Exists(fp) || Directory.Exists(fp))) {
            throw new WireEx("exists", "exists: " + fp);
        }
        byte[] bytes = Convert.FromBase64String(GetStr(p, "data"));
        string want = GetStr(p, "sha256");
        if (!string.IsNullOrEmpty(want)) {
            string got = HexSha256(bytes, 0, bytes.Length);
            if (!got.Equals(want, StringComparison.OrdinalIgnoreCase)) {
                throw new WireEx("bad_request", "sha256 mismatch");
            }
        }
        EnsureParentDir(fp);
        string parent = Path.GetDirectoryName(fp);
        string tmp = Path.Combine(parent, ".ir-tmp-" + Guid.NewGuid().ToString("N"));
        try {
            File.WriteAllBytes(tmp, bytes);
            AtomicMoveReplace(tmp, fp);
            tmp = null;
        } finally {
            if (tmp != null) { try { File.Delete(tmp); } catch {} }
        }
        return new Dictionary<string, object>(StringComparer.Ordinal);
    }

    object HandleWritePart(Dictionary<string, object> p) {
        string fp = ResolvePath(GetStr(p, "path"), GetStrList(p, "scope"));
        string uid = GetStr(p, "upload");
        if (!IsHex(uid, 16, 64)) throw new WireEx("bad_request", "invalid upload id");
        EnsureParentDir(fp);
        string part = Path.Combine(Path.GetDirectoryName(fp), ".ir-part-" + uid);
        byte[] bytes = Convert.FromBase64String(GetStr(p, "data"));
        long off = GetLong(p, "offset", 0L);
        FileMode mode = (off == 0) ? FileMode.Create : FileMode.OpenOrCreate;
        using (var fs = new FileStream(part, mode, FileAccess.Write, FileShare.None)) {
            if (off > 0) fs.Seek(off, SeekOrigin.Begin);
            if (bytes.Length > 0) fs.Write(bytes, 0, bytes.Length);
        }
        lock (_partsLock) {
            _parts[uid] = part;
        }
        return new Dictionary<string, object>(StringComparer.Ordinal);
    }

    object HandleWriteDone(Dictionary<string, object> p) {
        string fp = ResolvePath(GetStr(p, "path"), GetStrList(p, "scope"));
        string uid = GetStr(p, "upload");
        string part = null;
        lock (_partsLock) {
            if (_parts.TryGetValue(uid, out part)) _parts.Remove(uid);
        }
        if (string.IsNullOrEmpty(part)) {
            part = Path.Combine(Path.GetDirectoryName(fp), ".ir-part-" + uid);
        }
        if (!File.Exists(part)) throw new WireEx("not_found", "part not found");
        string want = GetStr(p, "sha256");
        if (!string.IsNullOrEmpty(want)) {
            string got = HexSha256File(part, 0);
            if (!got.Equals(want, StringComparison.OrdinalIgnoreCase)) {
                try { File.Delete(part); } catch {}
                throw new WireEx("bad_request", "sha256 mismatch");
            }
        }
        bool replace = GetBool(p, "replace", false);
        if (!replace && (File.Exists(fp) || Directory.Exists(fp))) {
            try { File.Delete(part); } catch {}
            throw new WireEx("exists", "exists: " + fp);
        }
        AtomicMoveReplace(part, fp);
        return new Dictionary<string, object>(StringComparer.Ordinal);
    }

    object HandleWriteDrop(Dictionary<string, object> p) {
        string uid = GetStr(p, "upload");
        string part = null;
        lock (_partsLock) {
            if (_parts.TryGetValue(uid, out part)) _parts.Remove(uid);
        }
        if (!string.IsNullOrEmpty(part)) {
            try { File.Delete(part); } catch {}
        }
        return new Dictionary<string, object>(StringComparer.Ordinal);
    }

    object HandleMkdir(Dictionary<string, object> p) {
        string fp = ResolvePath(GetStr(p, "path"), GetStrList(p, "scope"));
        Directory.CreateDirectory(fp);
        return new Dictionary<string, object>(StringComparer.Ordinal);
    }

    void PumpStream(Stream stream, string rid, bool isErr) {
        byte[] buf = new byte[8192];
        char[] chars = new char[8192];
        Decoder dec = Encoding.UTF8.GetDecoder();
        try {
            while (true) {
                int n = stream.Read(buf, 0, buf.Length);
                if (n <= 0) break;
                int cn = dec.GetChars(buf, 0, n, chars, 0, false);
                if (cn > 0) {
                    var ev = new Dictionary<string, object>(StringComparer.Ordinal);
                    ev["run"] = rid;
                    ev["data"] = new string(chars, 0, cn);
                    if (isErr) ev["err"] = true;
                    Emit("run.out", ev);
                }
            }
            int tail = dec.GetChars(buf, 0, 0, chars, 0, true);
            if (tail > 0) {
                var ev = new Dictionary<string, object>(StringComparer.Ordinal);
                ev["run"] = rid;
                ev["data"] = new string(chars, 0, tail);
                if (isErr) ev["err"] = true;
                Emit("run.out", ev);
            }
        } catch {}
    }

    object HandleRun(Dictionary<string, object> p) {
        bool shellAllowed;
        lock (_cfgLock) { shellAllowed = _shellOn; }
        if (!shellAllowed) throw new WireEx("denied", "shell execution disabled on this computer");
        string rid = GetStr(p, "run");
        string line = GetStr(p, "line");
        string shell = GetStr(p, "shell");
        string cwd = ResolvePath(GetStr(p, "cwd"), null);
        if (!Directory.Exists(cwd)) throw new WireEx("not_found", "no such directory: " + cwd);

        var psi = new ProcessStartInfo();
        if (shell.Equals("ps", StringComparison.OrdinalIgnoreCase)) {
            psi.FileName = FindPowerShell();
            psi.Arguments = "-NoLogo -NoProfile -NonInteractive -ExecutionPolicy Bypass -OutputFormat Text -Command " + BuildPowerShellCommand(line);
        } else {
            psi.FileName = "cmd.exe";
            psi.Arguments = "/d /s /c \"" + line + "\"";
        }
        psi.WorkingDirectory = cwd;
        psi.RedirectStandardOutput = true;
        psi.RedirectStandardError = true;
        psi.UseShellExecute = false;
        psi.CreateNoWindow = true;
        ApplyEnv(psi, GetStrList(p, "env"));

        Process proc;
        try {
            proc = Process.Start(psi);
        } catch (Exception ex) {
            var ev = new Dictionary<string, object>(StringComparer.Ordinal);
            ev["run"] = rid;
            ev["code"] = 127;
            ev["error"] = ex.Message;
            Emit("run.exit", ev);
            return new Dictionary<string, object>(StringComparer.Ordinal);
        }
        lock (_runsLock) { _runs[rid] = proc; }
        Task.Run(delegate {
            try {
                Task tOut = Task.Run(delegate { PumpStream(proc.StandardOutput.BaseStream, rid, false); });
                Task tErr = Task.Run(delegate { PumpStream(proc.StandardError.BaseStream, rid, true); });
                Task.WaitAll(tOut, tErr);
                proc.WaitForExit();
                int rc = proc.ExitCode;
                lock (_runsLock) { _runs.Remove(rid); }
                var ev = new Dictionary<string, object>(StringComparer.Ordinal);
                ev["run"] = rid;
                ev["code"] = rc;
                Emit("run.exit", ev);
            } catch (Exception ex) {
                lock (_runsLock) { _runs.Remove(rid); }
                var ev = new Dictionary<string, object>(StringComparer.Ordinal);
                ev["run"] = rid;
                ev["code"] = 1;
                ev["error"] = ex.Message;
                Emit("run.exit", ev);
            } finally {
                try { proc.Dispose(); } catch {}
            }
        });
        return new Dictionary<string, object>(StringComparer.Ordinal);
    }

    object HandleRunStop(Dictionary<string, object> p) {
        string rid = GetStr(p, "run");
        Process proc = null;
        lock (_runsLock) { _runs.TryGetValue(rid, out proc); }
        if (proc != null) KillProcessTree(proc);
        return new Dictionary<string, object>(StringComparer.Ordinal);
    }

    void PruneTerms() {
        long now = NowMs();
        lock (_termsLock) {
            var stale = new List<string>();
            foreach (var kv in _terms) {
                if (kv.Value.ExitedAt > 0 && now - kv.Value.ExitedAt > TermExitedTtlMs) stale.Add(kv.Key);
            }
            for (int i = 0; i < stale.Count; i++) _terms.Remove(stale[i]);
        }
    }

    object HandleTermOpen(Dictionary<string, object> p) {
        bool shellAllowed;
        lock (_cfgLock) { shellAllowed = _shellOn; }
        if (!shellAllowed) throw new WireEx("denied", "shell execution disabled on this computer");
        PruneTerms();
        string tid = GetStr(p, "term");
        if (string.IsNullOrEmpty(tid)) throw new WireEx("bad_request", "missing term id");
        string cwd = ResolvePath(GetStr(p, "cwd"), null);
        if (!Directory.Exists(cwd)) throw new WireEx("not_found", "no such directory: " + cwd);
        short cols = (short)Math.Max(1L, GetLong(p, "cols", 80L));
        short rows = (short)Math.Max(1L, GetLong(p, "rows", 24L));
        string line = GetStr(p, "line");
        string psExe = FindPowerShell();
        string cmdLine = string.IsNullOrEmpty(line) ? (psExe + " -NoLogo") : (psExe + " -NoLogo -Command " + line);
        IrConPty con = IrConPty.Start(cmdLine, cwd, cols, rows);

        var pCopy = new Dictionary<string, object>(p, StringComparer.Ordinal);
        pCopy["cwd"] = cwd;
        pCopy["cols"] = (int)cols;
        pCopy["rows"] = (int)rows;
        var entry = new TermEntry {
            Id = tid,
            Con = con,
            Params = pCopy,
            Started = NowMs(),
            Attached = true
        };
        lock (_termsLock) { _terms[tid] = entry; }

        Task.Run(delegate {
            byte[] buf = new byte[16384];
            try {
                while (true) {
                    int n = con.OutputStream.Read(buf, 0, buf.Length);
                    if (n <= 0) break;
                    long at;
                    bool emitNow;
                    lock (entry.Lock) {
                        at = entry.End;
                        for (int i = 0; i < n; i++) entry.Buf.Add(buf[i]);
                        entry.End = at + n;
                        if (entry.Buf.Count > TermRingMax) {
                            int drop = entry.Buf.Count - TermRingMax;
                            entry.Buf.RemoveRange(0, drop);
                            entry.Base += drop;
                        }
                        emitNow = entry.Attached;
                    }
                    if (emitNow) {
                        var ev = new Dictionary<string, object>(StringComparer.Ordinal);
                        ev["term"] = tid;
                        ev["at"] = at;
                        ev["data"] = Convert.ToBase64String(buf, 0, n);
                        Emit("term.out", ev);
                    }
                }
            } catch {}
            int rc = con.WaitExit();
            var exitInfo = new Dictionary<string, object>(StringComparer.Ordinal);
            exitInfo["term"] = tid;
            exitInfo["code"] = rc;
            bool emitExit;
            lock (entry.Lock) {
                entry.Exit = exitInfo;
                entry.ExitedAt = NowMs();
                emitExit = entry.Attached;
            }
            if (emitExit) Emit("term.exit", exitInfo);
            con.Dispose();
        });
        return new Dictionary<string, object>(StringComparer.Ordinal);
    }

    object HandleTermIn(Dictionary<string, object> p) {
        string tid = GetStr(p, "term");
        TermEntry entry;
        lock (_termsLock) { if (!_terms.TryGetValue(tid, out entry)) entry = null; }
        if (entry == null) throw new WireEx("not_found", "no such term: " + tid);
        byte[] bytes = Convert.FromBase64String(GetStr(p, "data"));
        if (bytes.Length > 0) {
            entry.Con.InputStream.Write(bytes, 0, bytes.Length);
            entry.Con.InputStream.Flush();
        }
        return new Dictionary<string, object>(StringComparer.Ordinal);
    }

    object HandleTermResize(Dictionary<string, object> p) {
        string tid = GetStr(p, "term");
        TermEntry entry;
        lock (_termsLock) { if (!_terms.TryGetValue(tid, out entry)) entry = null; }
        if (entry == null) throw new WireEx("not_found", "no such term: " + tid);
        entry.Con.Resize((short)GetLong(p, "cols", 0L), (short)GetLong(p, "rows", 0L));
        return new Dictionary<string, object>(StringComparer.Ordinal);
    }

    object HandleTermClose(Dictionary<string, object> p) {
        string tid = GetStr(p, "term");
        TermEntry entry;
        lock (_termsLock) { if (!_terms.TryGetValue(tid, out entry)) entry = null; }
        if (entry != null) entry.Con.Kill();
        return new Dictionary<string, object>(StringComparer.Ordinal);
    }

    object HandleTermList() {
        PruneTerms();
        var list = new List<object>();
        lock (_termsLock) {
            foreach (TermEntry e in _terms.Values) {
                lock (e.Lock) {
                    var st = new Dictionary<string, object>(e.Params, StringComparer.Ordinal);
                    st["term"] = e.Id;
                    st["started"] = e.Started;
                    st["base"] = e.Base;
                    st["end"] = e.End;
                    if (e.Exit != null) st["exit"] = e.Exit;
                    list.Add(st);
                }
            }
        }
        var res = new Dictionary<string, object>(StringComparer.Ordinal);
        res["terms"] = list;
        return res;
    }

    object HandleTermAttach(Dictionary<string, object> p) {
        string tid = GetStr(p, "term");
        TermEntry entry;
        lock (_termsLock) { if (!_terms.TryGetValue(tid, out entry)) entry = null; }
        if (entry == null) throw new WireEx("not_found", "no such term: " + tid);
        long fromReq = Math.Max(0L, GetLong(p, "from", 0L));
        long start;
        byte[] chunk = null;
        Dictionary<string, object> exitInfo;
        lock (entry.Lock) {
            entry.Attached = true;
            start = Math.Max(fromReq, entry.Base);
            if (start < entry.End) {
                int idx = (int)(start - entry.Base);
                int cnt = (int)(entry.End - start);
                chunk = entry.Buf.GetRange(idx, cnt).ToArray();
            }
            exitInfo = entry.Exit;
        }
        if (chunk != null && chunk.Length > 0) {
            var ev = new Dictionary<string, object>(StringComparer.Ordinal);
            ev["term"] = tid;
            ev["at"] = start;
            ev["data"] = Convert.ToBase64String(chunk);
            Emit("term.out", ev);
        }
        if (exitInfo != null) Emit("term.exit", exitInfo);
        return new Dictionary<string, object>(StringComparer.Ordinal);
    }

    object HandleGrant(Dictionary<string, object> p) {
        bool shellVal;
        List<string> rootsCopy;
        lock (_cfgLock) {
            if (HasKey(p, "shell")) _shellOn = GetBool(p, "shell", _shellOn);
            bool only = GetBool(p, "only", false);
            List<string> given = GetStrList(p, "roots");
            if (only) {
                _roots = given;
            } else if (given.Count > 0) {
                for (int i = 0; i < given.Count; i++) {
                    bool found = false;
                    for (int j = 0; j < _roots.Count; j++) {
                        if (_roots[j].Equals(given[i], StringComparison.OrdinalIgnoreCase)) { found = true; break; }
                    }
                    if (!found) _roots.Add(given[i]);
                }
            }
            shellVal = _shellOn;
            rootsCopy = new List<string>(_roots);
            try {
                var cfg = new Dictionary<string, object>(StringComparer.Ordinal);
                cfg["url"] = _url;
                cfg["token"] = _token;
                cfg["name"] = _name;
                cfg["shell"] = shellVal;
                cfg["roots"] = rootsCopy;
                string tmp = _cfgPath + ".tmp";
                File.WriteAllText(tmp, IrJson.Stringify(cfg), new UTF8Encoding(false));
                AtomicMoveReplace(tmp, _cfgPath);
            } catch {}
        }
        var res = new Dictionary<string, object>(StringComparer.Ordinal);
        res["shell"] = shellVal;
        res["roots"] = rootsCopy;
        return res;
    }
}
'@

function Invoke-AgentLoop([string]$CfgFile) {
  if (-not ('IrConnectAgent' -as [type])) {
    Add-Type -TypeDefinition $AgentSource -Language CSharp -ErrorAction Stop | Out-Null
  }
  [IrConnectAgent]::RunLoop($CfgFile)
}

if ($Mode -eq 'run') {
  Invoke-AgentLoop $ConfigPath
  exit 0
}

$Origin = $Origin.TrimEnd('/')
if (-not $Origin -or -not $Code) {
  Write-Error "Usage: powershell -c `"& ([scriptblock]::Create((irm '$Origin/connect.ps1'))) '<origin>' '<code>' [--no-service]`""
  exit 2
}

Write-Host 'Stopping legacy iridium computer processes (if any)...'
Stop-LegacyIr

$stateDir = Get-StateDir
$key = Get-ShortHash $Origin
Stop-PriorConnect $key ([bool]$NoService)

$agentPath = Join-Path $stateDir 'connect.ps1'
Invoke-WebRequest -UseBasicParsing -UserAgent $UserAgent -Uri "$Origin/connect.ps1" -OutFile $agentPath

$rawName = if ($Name) { $Name } else { $env:COMPUTERNAME }
$baseName = ($rawName -replace '[^A-Za-z0-9_-]', '')
if ($baseName.Length -gt 12) { $baseName = $baseName.Substring(0, 12) }
if (-not $baseName) { $baseName = 'windows' }
$shellEnabled = -not $NoShell
$arch = if ([Environment]::Is64BitOperatingSystem) {
  if (@($env:PROCESSOR_ARCHITEW6432, $env:PROCESSOR_ARCHITECTURE) -contains 'ARM64') { 'arm64' } else { 'amd64' }
} else { '386' }

$reqId = $null
$chosen = $baseName
for ($i = 0; $i -lt 10; $i++) {
  $cand = if ($i -eq 0) { $baseName } else { ($baseName.Substring(0, [Math]::Min(9, $baseName.Length))) + "-$($i + 1)" }
  try {
    $resp = Invoke-RestMethod -Method Post -UserAgent $UserAgent -Uri "$Origin/v1/internal/pair" -ContentType 'application/json' -Body (@{
      name = $cand; os = 'windows'; arch = $arch; program = 'ir-script 1'; shell = $shellEnabled; joinCode = $Code
    } | ConvertTo-Json -Compress)
    if ($resp.request) { $reqId = $resp.request; $chosen = $cand; break }
  } catch {
    if ($_.Exception.Response -and $_.Exception.Response.StatusCode.value__ -eq 409) { continue }
    throw
  }
}
if (-not $reqId) { throw 'Pairing failed' }

$token = ''
for ($i = 0; $i -lt 100; $i++) {
  $st = Invoke-RestMethod -Method Get -UserAgent $UserAgent -Uri "$Origin/v1/internal/pair/$reqId"
  if ($st.status -eq 'allowed' -and $st.token) { $token = $st.token; break }
  if ($st.status -in @('denied', 'expired')) { throw "Pairing not completed: $($st.status)" }
  Start-Sleep -Milliseconds 300
}
if (-not $token) { throw 'Pairing timed out' }

$cfgFile = Join-Path $stateDir "$key.json"
$cfgJson = @{ url = $Origin; token = $token; name = $chosen; shell = $shellEnabled; roots = @() } | ConvertTo-Json -Compress
[System.IO.File]::WriteAllText($cfgFile, $cfgJson, (New-Object System.Text.UTF8Encoding($false)))

if ($NoService) {
  Write-Host "Paired as $chosen. Running in foreground (no background service registered; press Ctrl+C to stop)..."
  Invoke-AgentLoop $cfgFile
  exit 0
}

$taskName = "IridiumConnect-$key"
$argStr = "-WindowStyle Hidden -NoProfile -ExecutionPolicy Bypass -File `"$agentPath`" -Mode run -ConfigPath `"$cfgFile`""
$userId = if ($env:USERDOMAIN) { "$env:USERDOMAIN\$env:USERNAME" } else { $env:USERNAME }
$xmlFile = Join-Path $stateDir "$key-task.xml"
$taskXml = @"
<?xml version="1.0" encoding="UTF-16"?>
<Task version="1.2" xmlns="http://schemas.microsoft.com/windows/2004/02/mit/task">
  <RegistrationInfo>
    <Description>Iridium personal computer connector ($(Escape-Xml $Origin))</Description>
  </RegistrationInfo>
  <Triggers>
    <LogonTrigger>
      <Enabled>true</Enabled>
      <UserId>$(Escape-Xml $userId)</UserId>
    </LogonTrigger>
  </Triggers>
  <Principals>
    <Principal id="Author">
      <UserId>$(Escape-Xml $userId)</UserId>
      <LogonType>InteractiveToken</LogonType>
      <RunLevel>LeastPrivilege</RunLevel>
    </Principal>
  </Principals>
  <Settings>
    <MultipleInstancesPolicy>IgnoreNew</MultipleInstancesPolicy>
    <DisallowStartIfOnBatteries>false</DisallowStartIfOnBatteries>
    <StopIfGoingOnBatteries>false</StopIfGoingOnBatteries>
    <AllowHardTerminate>true</AllowHardTerminate>
    <StartWhenAvailable>true</StartWhenAvailable>
    <RunOnlyIfNetworkAvailable>false</RunOnlyIfNetworkAvailable>
    <IdleSettings>
      <StopOnIdleEnd>false</StopOnIdleEnd>
      <RestartOnIdle>false</RestartOnIdle>
    </IdleSettings>
    <AllowStartOnDemand>true</AllowStartOnDemand>
    <Enabled>true</Enabled>
    <Hidden>false</Hidden>
    <RunOnlyIfIdle>false</RunOnlyIfIdle>
    <ExecutionTimeLimit>PT0S</ExecutionTimeLimit>
    <Priority>7</Priority>
    <RestartOnFailure>
      <Interval>PT1M</Interval>
      <Count>999</Count>
    </RestartOnFailure>
  </Settings>
  <Actions Context="Author">
    <Exec>
      <Command>powershell.exe</Command>
      <Arguments>$(Escape-Xml $argStr)</Arguments>
    </Exec>
  </Actions>
</Task>
"@
[System.IO.File]::WriteAllText($xmlFile, ($taskXml -replace "`r?`n", "`r`n"), (New-Object System.Text.UnicodeEncoding($false, $true)))

$registered = $false
try {
  & schtasks.exe /Create /TN $taskName /XML $xmlFile /F 2>$null | Out-Null
  if ($LASTEXITCODE -eq 0) {
    & schtasks.exe /Run /TN $taskName 2>$null | Out-Null
    if ($LASTEXITCODE -eq 0) {
      $registered = $true
      Write-Host "Started and registered background logon task ($taskName)."
    }
  }
} catch {}

if (-not $registered) {
  Start-Process -WindowStyle Hidden -FilePath 'powershell.exe' -ArgumentList $argStr
  Write-Host "Started in background (task registration unavailable)."
}
