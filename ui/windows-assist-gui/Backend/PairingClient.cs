using System.Diagnostics;
using System.Net;
using System.Text.Json;
using System.Text.RegularExpressions;

namespace WindowsAgent.AssistGui.Backend;

internal sealed record PairingTicket(string Address, string Pin, long Expires)
{
    public static bool IsPrivate(string host) =>
        IPAddress.TryParse(host, out var ip) && ip.ToString() == host &&
        ip.GetAddressBytes() is [10, _, _, _] or [172, >= 16 and <= 31, _, _] or [192, 168, _, _];

    public bool ValidFor(string host, long now) =>
        IsPrivate(host) && IPEndPoint.TryParse(Address, out var endpoint) &&
        endpoint.Address.ToString() == host && endpoint.Port >= 1024 && endpoint.ToString() == Address &&
        Pin is { Length: 64 } && Pin.All(Uri.IsHexDigit) && Pin == Pin.ToLowerInvariant() &&
        Expires > now && Expires <= now + 660;
}

internal sealed record PairingEvent(string Event, PairingTicket? Ticket = null, bool? Bonjour = null,
    string? Operation = null, string? Version = null, bool? EnableSftp = null, string? Digest = null);

// The dedicated duplex pipe belongs to one invitation. EOF cancels until
// the operator submits a code. Never terminate an approved installer tree.
internal sealed class PairingClient(string host)
{
    private StreamWriter? _input;
    private string _state = "opening";
    public bool Cancellable => _state is "opening" or "listening" or "approval";
    public bool AwaitingCode => _state == "approval";
    public bool Cancelled => _state == "cancelled";

    internal PairingEvent Parse(string line)
    {
        var e = JsonSerializer.Deserialize<PairingEvent>(line, BackendProtocol.JsonOptions);
        var valid = (_state, e) switch
        {
            ("opening", { Event: "listening", Ticket: { } t, Bonjour: not null, Operation: null,
                Version: null, EnableSftp: null, Digest: null }) =>
                t.ValidFor(host, DateTimeOffset.UtcNow.ToUnixTimeSeconds()),
            ("listening", { Event: "approval", Ticket: null, Bonjour: null, Operation: "install" or "repair",
                Version: { } v, EnableSftp: not null, Digest: null }) =>
                Regex.IsMatch(v, @"\Agit-[a-f0-9]{40}(-dirty)?\z"),
            ("approved", { Event: "applying", Ticket: null, Bonjour: null, Operation: null,
                Version: null, EnableSftp: null, Digest: null }) => true,
            ("applying", { Event: "installed", Ticket: null, Bonjour: null, Operation: null,
                Version: null, EnableSftp: null, Digest: { Length: 64 } d }) => d.All(Uri.IsHexDigit),
            _ => false,
        };
        if (!valid || e is null)
            throw new BackendProtocolException("Unexpected setup event.");
        _state = e.Event;
        return e;
    }

    public void Cancel()
    {
        if (!Cancellable) return;
        _state = "cancelled";
        _input?.Close();
    }

    public static bool ValidCode(string value) => value.Length == 12 && value.All(Uri.IsHexDigit);

    public void Approve(string code)
    {
        if (!AwaitingCode || !ValidCode(code) || _input is null)
            throw new InvalidOperationException("No pending request or invalid code.");
        _state = "approved";
        _input.WriteLine(code);
        _input.Flush();
    }

    public async Task RunAsync(Action<PairingEvent> changed)
    {
        if (!PairingTicket.IsPrivate(host)) throw new ArgumentException("Choose a private IPv4 address.");
        var info = BackendClient.StartInfo();
        info.ArgumentList.Add("--pair");
        using var process = Process.Start(info) ?? throw new BackendProtocolException("Cannot start setup backend.");
        using var input = process.StandardInput;
        _input = input;
        var error = process.StandardError.ReadToEndAsync();
        input.WriteLine(host);
        input.Flush();
        while (await process.StandardOutput.ReadLineAsync() is { } line)
        {
            if (!Cancelled) changed(Parse(line));
        }
        await process.WaitForExitAsync();
        var details = (await error).Trim();
        if (Cancelled) return;
        if (process.ExitCode != 0 || _state != "installed")
            throw new BackendProtocolException(details.Length == 0 ? "Setup ended without a confirmed result." : details);
    }
}
