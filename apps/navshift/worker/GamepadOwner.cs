using System.Diagnostics;
using System.Runtime.InteropServices;
using System.Runtime.Versioning;
using System.Security.Principal;
using System.Text.Json;
using Microsoft.Win32.SafeHandles;

[SupportedOSPlatform("windows")]
internal static class GamepadOwner
{
    private static readonly string root = Path.Combine(
        Environment.GetFolderPath(Environment.SpecialFolder.ProgramFiles),
        "Nefarius Software Solutions", "HidHide");
    private static readonly string cli = File.Exists(Path.Combine(root, "HidHideCLI.exe"))
        ? Path.Combine(root, "HidHideCLI.exe") : Path.Combine(root, "x64", "HidHideCLI.exe");

    private static string Run(string file, params string[] arguments)
    {
        var info = new ProcessStartInfo(file) {
            UseShellExecute = false, CreateNoWindow = true, RedirectStandardOutput = true,
            RedirectStandardError = true, WorkingDirectory = Path.GetDirectoryName(file)!
        };
        foreach (var argument in arguments) info.ArgumentList.Add(argument);
        using var process = Process.Start(info) ?? throw new IOException("Cannot start device tool");
        var output = process.StandardOutput.ReadToEndAsync();
        var errors = process.StandardError.ReadToEndAsync();
        if (!process.WaitForExit(8000))
        {
            process.Kill();
            throw new TimeoutException("Device tool timeout");
        }
        if (process.ExitCode != 0) throw new IOException($"Device tool failed: {process.ExitCode}");
        if (!string.IsNullOrWhiteSpace(errors.Result)) throw new IOException(errors.Result);
        return output.Result;
    }

    private static HashSet<string> Rules() => new(
        Run(cli, "--cloak-state", "--inv-state", "--dev-list", "--app-list")
            .Split('\n', StringSplitOptions.TrimEntries | StringSplitOptions.RemoveEmptyEntries),
        StringComparer.OrdinalIgnoreCase);

    private static (string Id, string Link) Device()
    {
        using var json = JsonDocument.Parse(Run(cli, "--dev-gaming"));
        return json.RootElement.EnumerateArray().SelectMany(group => group.GetProperty("devices").EnumerateArray())
            .Where(d => d.GetProperty("present").GetBoolean() && d.GetProperty("gamingDevice").GetBoolean())
            .Select(d => (Id: d.GetProperty("deviceInstancePath").GetString()!,
                          Link: d.GetProperty("symbolicLink").GetString()!))
            .Single(d => d.Id.StartsWith(@"HID\", StringComparison.OrdinalIgnoreCase) &&
                (d.Id.Contains("VID&122DC8_PID&6012", StringComparison.OrdinalIgnoreCase) ||
                 d.Id.Contains("VID_2DC8&PID_6012", StringComparison.OrdinalIgnoreCase)));
    }

    private const int AccessDenied = 5;
    [DllImport("kernel32.dll", CharSet = CharSet.Unicode, SetLastError = true, ExactSpelling = true)]
    private static extern SafeFileHandle CreateFileW(string path, uint access, FileShare share,
        IntPtr security, FileMode mode, uint flags, IntPtr template);

    // This process is deliberately outside the allowlist. Test the same HID
    // interface before and after routing, without consuming any input reports.
    private static int ReadAccess(string link)
    {
        if (!link.StartsWith(@"\\?\hid#", StringComparison.OrdinalIgnoreCase))
            throw new IOException("Expected a local HID interface");
        using var handle = CreateFileW(link, 0x80000000, FileShare.ReadWrite,
            IntPtr.Zero, FileMode.Open, 0, IntPtr.Zero);
        return handle.IsInvalid ? Marshal.GetLastWin32Error() : 0;
    }

    private static void Refresh(string id) =>
        Run(Path.Combine(Environment.SystemDirectory, "pnputil.exe"), "/restart-device", id);

    private static void Restore(string id, string exe, bool addedApp, bool enabled)
    {
        var hide = $"--dev-hide \"{id}\"";
        var app = $"--app-reg \"{exe}\"";
        // Never replace the user's lists or disable another device's active rule.
        for (int attempt = 0; ; ++attempt)
        {
            try
            {
                var current = Rules();
                var changes = new List<string>();
                if (enabled && !current.Any(rule => rule.StartsWith("--dev-hide ") &&
                        !rule.Equals(hide, StringComparison.OrdinalIgnoreCase)))
                    changes.Add("--cloak-off");
                changes.AddRange(["--dev-unhide", id]);
                if (addedApp) changes.AddRange(["--app-unreg", exe]);
                Run(cli, changes.ToArray());
                var after = Rules();
                if (after.Contains(hide) || (addedApp && after.Contains(app)) ||
                    (changes.Contains("--cloak-off") && !after.Contains("--cloak-off")))
                    throw new IOException("Restore incomplete");
                break;
            }
            catch when (attempt < 9) { Thread.Sleep(300); }
        }
        // Steam needs a fresh arrival notification. An unplugged pad will provide its own.
        try { Refresh(id); }
        catch (IOException) when (!Run(cli, "--dev-gaming").Contains(id.Replace(@"\", @"\\"), StringComparison.OrdinalIgnoreCase)) { }
    }

    // A separate process owns the changes, so even a crashing HUD releases the pad.
    public static int RunLease(int pid)
    {
        try
        {
            using var parent = Process.GetProcessById(pid);
            var exe = Path.GetFullPath(Path.Combine(AppContext.BaseDirectory, "..", "navshift.exe"));
            if (!exe.Equals(parent.MainModule?.FileName, StringComparison.OrdinalIgnoreCase)) return 10;
            using var ready = EventWaitHandle.OpenExisting($@"Local\Navshift.Ready.{pid}");
            using var release = EventWaitHandle.OpenExisting($@"Local\Navshift.Release.{pid}");
            using var identity = WindowsIdentity.GetCurrent();
            if (!new WindowsPrincipal(identity).IsInRole(WindowsBuiltInRole.Administrator)) return 11;
            if (!File.Exists(cli)) return 12;

            var rules = Rules();
            if (!rules.Contains("--inv-off") || rules.Any(s => s.EndsWith("steam.exe\"", StringComparison.OrdinalIgnoreCase)
                || s.EndsWith("steamwebhelper.exe\"", StringComparison.OrdinalIgnoreCase))) return 13;
            var (id, link) = Device();
            var hide = $"--dev-hide \"{id}\"";
            var app = $"--app-reg \"{exe}\"";
            bool enable = rules.Contains("--cloak-off");
            if ((!enable && !rules.Contains("--cloak-on")) || rules.Contains(hide) ||
                (enable && rules.Any(r => r.StartsWith("--dev-hide ")))) return 14;
            if (parent.HasExited || release.WaitOne(0)) return 0;
            if (ReadAccess(link) != 0) return 19;
            try
            {
                Run(cli, "--app-reg", exe, "--dev-hide", id, "--cloak-on");
                var check = Rules();
                if (!check.Contains(app) || !check.Contains(hide) || !check.Contains("--cloak-on")) return 15;
                Refresh(id);
                // A missing or restarting device is not proof of isolation.
                if (ReadAccess(link) != AccessDenied) return 19;
                ready.Set();
                while (!release.WaitOne(1000) && !parent.HasExited)
                    if (ReadAccess(link) != AccessDenied) return 19;
            }
            finally { Restore(id, exe, !rules.Contains(app), enable); }
            return 0;
        }
        catch (Exception ex)
        {
            Console.Error.WriteLine(ex.Message);
            return 16;
        }
    }
}
