param(
    [string]$Root = (Split-Path -Parent $PSScriptRoot),
    [string]$Executable = (Join-Path $Root 'dist\windows-amd64\gide.exe'),
    [string]$RuntimeArchive = (Join-Path $Root 'assets\runtime.zip'),
    [string]$RuntimeDirectory = (Join-Path $Root '.tmp\terminal-smoke-runtime'),
    [string]$JavaHome = $env:JAVA_HOME,
    [int]$TimeoutSeconds = 120,
    [string]$ResultPath = (Join-Path $Root 'dist\windows-amd64\TERMINAL_SMOKE_RESULT.json')
)

$ErrorActionPreference = 'Stop'

if ([Environment]::OSVersion.Platform -ne [PlatformID]::Win32NT) {
    throw 'The ConPTY terminal smoke test requires Windows.'
}
if (-not (Test-Path -LiteralPath $Executable -PathType Leaf)) {
    throw "gide executable not found: $Executable"
}
if (-not (Test-Path -LiteralPath $RuntimeArchive -PathType Leaf)) {
    throw "runtime archive not found: $RuntimeArchive"
}
if ([string]::IsNullOrWhiteSpace($JavaHome) -or -not (Test-Path -LiteralPath (Join-Path $JavaHome 'bin\java.exe') -PathType Leaf)) {
    throw 'Set JAVA_HOME to a JDK 21+ installation or pass -JavaHome.'
}

$work = Join-Path $Root ('.tmp\terminal-smoke-' + [guid]::NewGuid().ToString('N'))
$project = Join-Path $work 'project'
$sourceDirectory = Join-Path $project 'src\main\java\com\example'
$config = Join-Path $work 'config.json'
$runtimeDirectory = $RuntimeDirectory
$rawOutputPath = $ResultPath + '.raw'
New-Item -ItemType Directory -Path $sourceDirectory -Force | Out-Null

try {
    [IO.File]::WriteAllText(
        (Join-Path $sourceDirectory 'App.java'),
        "package com.example;`npublic class App { public static void main(String[] args) { System.out.println(10); } }`n"
    )
    $configJson = @{
        theme = 'Dark'
        recentProjects = @($project)
        keymap = $null
        runConfigs = @{}
    } | ConvertTo-Json -Depth 5
    [IO.File]::WriteAllText($config, $configJson, (New-Object Text.UTF8Encoding($false)))

    $env:JAVA_HOME = $JavaHome
    $env:GIDE_RUNTIME_DIR = $runtimeDirectory
    $env:GIDE_RUNTIME_ARCHIVE = $RuntimeArchive
    $env:TERM = 'xterm-256color'

    Add-Type -TypeDefinition @'
using System;
using System.Diagnostics;
using System.IO;
using System.Runtime.InteropServices;
using System.Text;
using System.Threading;
using Microsoft.Win32.SafeHandles;

public static class GideConPtySmoke
{
    [StructLayout(LayoutKind.Sequential)]
    public struct COORD { public short X; public short Y; }

    [StructLayout(LayoutKind.Sequential, CharSet = CharSet.Unicode)]
    public struct STARTUPINFO
    {
        public int cb;
        public string lpReserved;
        public string lpDesktop;
        public string lpTitle;
        public int dwX;
        public int dwY;
        public int dwXSize;
        public int dwYSize;
        public int dwXCountChars;
        public int dwYCountChars;
        public int dwFillAttribute;
        public int dwFlags;
        public short wShowWindow;
        public short cbReserved2;
        public IntPtr lpReserved2;
        public IntPtr hStdInput;
        public IntPtr hStdOutput;
        public IntPtr hStdError;
    }

    [StructLayout(LayoutKind.Sequential, CharSet = CharSet.Unicode)]
    public struct STARTUPINFOEX
    {
        public STARTUPINFO StartupInfo;
        public IntPtr lpAttributeList;
    }

    [StructLayout(LayoutKind.Sequential)]
    public struct PROCESS_INFORMATION
    {
        public IntPtr hProcess;
        public IntPtr hThread;
        public int dwProcessId;
        public int dwThreadId;
    }

    [DllImport("kernel32.dll", SetLastError = true)]
    static extern bool CreatePipe(out IntPtr hReadPipe, out IntPtr hWritePipe, IntPtr lpPipeAttributes, int nSize);

    [DllImport("kernel32.dll", SetLastError = true)]
    static extern int CreatePseudoConsole(COORD size, IntPtr hInput, IntPtr hOutput, int dwFlags, out IntPtr phPC);

    [DllImport("kernel32.dll", SetLastError = true)]
    static extern void ClosePseudoConsole(IntPtr hPC);

    [DllImport("kernel32.dll", SetLastError = true)]
    static extern bool InitializeProcThreadAttributeList(IntPtr lpAttributeList, int dwAttributeCount, int dwFlags, ref IntPtr lpSize);

    [DllImport("kernel32.dll", SetLastError = true)]
    static extern bool UpdateProcThreadAttribute(IntPtr lpAttributeList, int dwFlags, IntPtr attribute, IntPtr lpValue, IntPtr cbSize, IntPtr lpPreviousValue, IntPtr lpReturnSize);

    [DllImport("kernel32.dll", SetLastError = true)]
    static extern void DeleteProcThreadAttributeList(IntPtr lpAttributeList);

    [DllImport("kernel32.dll", SetLastError = true, CharSet = CharSet.Unicode)]
    static extern bool CreateProcess(string lpApplicationName, string lpCommandLine, IntPtr lpProcessAttributes, IntPtr lpThreadAttributes, bool bInheritHandles, int dwCreationFlags, IntPtr lpEnvironment, string lpCurrentDirectory, ref STARTUPINFOEX lpStartupInfo, out PROCESS_INFORMATION lpProcessInformation);

    [DllImport("kernel32.dll", SetLastError = true)]
    static extern int WaitForSingleObject(IntPtr hHandle, int dwMilliseconds);

    [DllImport("kernel32.dll", SetLastError = true)]
    static extern bool GetExitCodeProcess(IntPtr hProcess, out int lpExitCode);

    [DllImport("kernel32.dll", SetLastError = true)]
    static extern bool TerminateProcess(IntPtr hProcess, int uExitCode);

    [DllImport("kernel32.dll", SetLastError = true)]
    static extern bool CloseHandle(IntPtr hObject);

    const int EXTENDED_STARTUPINFO_PRESENT = 0x00080000;
    const int PSEUDOCONSOLE_ATTRIBUTE = 0x00020016;

    static void Win32(bool ok, string operation)
    {
        if (!ok) throw new InvalidOperationException(operation + " failed with Win32 error " + Marshal.GetLastWin32Error());
    }

    public static int Run(string executable, string config, string project, string workingDirectory, string rawOutputPath, string resultPath, int timeoutSeconds)
    {
        IntPtr inputRead = IntPtr.Zero, inputWrite = IntPtr.Zero;
        IntPtr outputRead = IntPtr.Zero, outputWrite = IntPtr.Zero;
        IntPtr pseudoConsole = IntPtr.Zero;
        IntPtr attributeList = IntPtr.Zero;
        IntPtr process = IntPtr.Zero, thread = IntPtr.Zero;
        FileStream outputStream = null, inputStream = null;
        Thread reader = null;
        int exitCode = -1;
        bool timedOut = false;
        bool ready = false;
        bool keysSent = false;
        bool processExited = false;
        long firstOutputMs = -1;
        long readyMs = -1;
        var output = new StringBuilder();
        var sync = new object();
        var started = Stopwatch.StartNew();

        try
        {
            Win32(CreatePipe(out inputRead, out inputWrite, IntPtr.Zero, 0), "CreatePipe(input)");
            Win32(CreatePipe(out outputRead, out outputWrite, IntPtr.Zero, 0), "CreatePipe(output)");

            COORD size = new COORD();
            size.X = 120;
            size.Y = 40;
            int hr = CreatePseudoConsole(size, inputRead, outputWrite, 0, out pseudoConsole);
            if (hr != 0) throw new InvalidOperationException("CreatePseudoConsole failed with HRESULT 0x" + hr.ToString("X8"));

            IntPtr attributeSize = IntPtr.Zero;
            InitializeProcThreadAttributeList(IntPtr.Zero, 1, 0, ref attributeSize);
            attributeList = Marshal.AllocHGlobal(attributeSize);
            Win32(InitializeProcThreadAttributeList(attributeList, 1, 0, ref attributeSize), "InitializeProcThreadAttributeList");
            Win32(UpdateProcThreadAttribute(attributeList, 0, new IntPtr(PSEUDOCONSOLE_ATTRIBUTE), pseudoConsole, new IntPtr(IntPtr.Size), IntPtr.Zero, IntPtr.Zero), "UpdateProcThreadAttribute");

            STARTUPINFOEX startup = new STARTUPINFOEX();
            startup.StartupInfo.cb = Marshal.SizeOf(typeof(STARTUPINFOEX));
            startup.lpAttributeList = attributeList;

            string commandLine = "\"" + executable + "\" --config \"" + config + "\" \"" + project + "\"";
            PROCESS_INFORMATION processInfo;
            Win32(CreateProcess(executable, commandLine, IntPtr.Zero, IntPtr.Zero, false, EXTENDED_STARTUPINFO_PRESENT, IntPtr.Zero, workingDirectory, ref startup, out processInfo), "CreateProcess");
            process = processInfo.hProcess;
            thread = processInfo.hThread;

            CloseHandle(inputRead); inputRead = IntPtr.Zero;
            CloseHandle(outputWrite); outputWrite = IntPtr.Zero;

            outputStream = new FileStream(new SafeFileHandle(outputRead, false), FileAccess.Read, 8192, false);
            inputStream = new FileStream(new SafeFileHandle(inputWrite, false), FileAccess.Write, 4096, false);
            outputRead = IntPtr.Zero;
            inputWrite = IntPtr.Zero;

            reader = new Thread(delegate()
            {
                byte[] buffer = new byte[8192];
                int count;
                while ((count = outputStream.Read(buffer, 0, buffer.Length)) > 0)
                {
                    lock (sync)
                    {
                        if (firstOutputMs < 0) firstOutputMs = started.ElapsedMilliseconds;
                        output.Append(Encoding.UTF8.GetString(buffer, 0, count));
                    }
                }
            });
            reader.IsBackground = true;
            reader.Start();

            while (!processExited)
            {
                int wait = WaitForSingleObject(process, 50);
                if (wait == 0)
                {
                    processExited = true;
                    Win32(GetExitCodeProcess(process, out exitCode), "GetExitCodeProcess");
                    break;
                }
                if (wait != 258) throw new InvalidOperationException("WaitForSingleObject failed with " + wait);

                string snapshot;
                lock (sync) snapshot = output.ToString();
                string plain = System.Text.RegularExpressions.Regex.Replace(snapshot, @"\x1b\[[0-?]*[ -/]*[@-~]", "");
                plain = System.Text.RegularExpressions.Regex.Replace(plain, @"\x1b\][^\x07]*(?:\x07|\x1b\\)", "");
                if (!ready && plain.Contains("JDT-LS") && plain.Contains("Ready"))
                {
                    ready = true;
                    readyMs = started.ElapsedMilliseconds;
                }
                if (ready && !keysSent)
                {
                    keysSent = true;
                    Send(inputStream, "\x1b[21~");
                    Thread.Sleep(250);
                    Send(inputStream, "\x02");
                    Thread.Sleep(250);
                    Send(inputStream, "\x13");
                    Thread.Sleep(250);
                    Send(inputStream, "\x1bOR");
                    Thread.Sleep(250);
                    Send(inputStream, "\x00");
                    Thread.Sleep(250);
                    Send(inputStream, "\x1b");
                    Thread.Sleep(250);
                    Send(inputStream, "\x0f");
                    Thread.Sleep(250);
                    Send(inputStream, "\x1b");
                    Thread.Sleep(250);
                    Send(inputStream, "\x03");
                }

                if (started.Elapsed.TotalSeconds > timeoutSeconds)
                {
                    timedOut = true;
                    TerminateProcess(process, 124);
                    WaitForSingleObject(process, 5000);
                    Win32(GetExitCodeProcess(process, out exitCode), "GetExitCodeProcess");
                    processExited = true;
                    break;
                }
            }
        }
        catch (Exception ex)
        {
            Console.Error.WriteLine(ex);
            if (process != IntPtr.Zero && !processExited)
            {
                TerminateProcess(process, 125);
                WaitForSingleObject(process, 5000);
                GetExitCodeProcess(process, out exitCode);
            }
        }
        finally
        {
            if (pseudoConsole != IntPtr.Zero)
            {
                ClosePseudoConsole(pseudoConsole);
                pseudoConsole = IntPtr.Zero;
            }
            if (reader != null) reader.Join(3000);
            if (outputStream != null) outputStream.Dispose();
            if (inputStream != null) inputStream.Dispose();
            if (inputRead != IntPtr.Zero) CloseHandle(inputRead);
            if (inputWrite != IntPtr.Zero) CloseHandle(inputWrite);
            if (outputRead != IntPtr.Zero) CloseHandle(outputRead);
            if (outputWrite != IntPtr.Zero) CloseHandle(outputWrite);
            if (attributeList != IntPtr.Zero)
            {
                DeleteProcThreadAttributeList(attributeList);
                Marshal.FreeHGlobal(attributeList);
            }
            if (thread != IntPtr.Zero) CloseHandle(thread);
            if (process != IntPtr.Zero) CloseHandle(process);
        }

        string captured;
        lock (sync) captured = output.ToString();
        File.WriteAllText(rawOutputPath, captured, new UTF8Encoding(false));
        string result = "{\"exitCode\":" + exitCode +
            ",\"ready\":" + ready.ToString().ToLowerInvariant() +
            ",\"keysSent\":" + keysSent.ToString().ToLowerInvariant() +
            ",\"timedOut\":" + timedOut.ToString().ToLowerInvariant() +
            ",\"firstOutputMs\":" + firstOutputMs +
            ",\"readyMs\":" + readyMs +
            ",\"elapsedMs\":" + started.ElapsedMilliseconds +
            ",\"outputBytes\":" + Encoding.UTF8.GetByteCount(captured) + "}";
        File.WriteAllText(resultPath, result, new UTF8Encoding(false));
        Console.WriteLine(result);
        return timedOut || !ready || !keysSent || exitCode != 0 ? 1 : 0;
    }

    static void Send(Stream stream, string value)
    {
        byte[] bytes = Encoding.UTF8.GetBytes(value);
        stream.Write(bytes, 0, bytes.Length);
        stream.Flush();
    }
}
'@

    $resultDirectory = Split-Path -Parent $ResultPath
    New-Item -ItemType Directory -Path $resultDirectory -Force | Out-Null
    $code = [GideConPtySmoke]::Run(
        $Executable,
        $config,
        $project,
        $Root,
        $rawOutputPath,
        $ResultPath,
        $TimeoutSeconds
    )
    if ($code -eq 0 -and (Test-Path -LiteralPath $rawOutputPath)) {
        Remove-Item -LiteralPath $rawOutputPath -Force
    }
    exit $code
}
finally {
    if (Test-Path -LiteralPath $work) {
        Remove-Item -LiteralPath $work -Recurse -Force
    }
}
