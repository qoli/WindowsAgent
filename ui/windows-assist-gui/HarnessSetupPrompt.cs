using System.Net;
using WindowsAgent.AssistGui.Backend;

namespace WindowsAgent.AssistGui;

internal static class HarnessSetupPrompt
{
    private const string Checkout = "Use a trusted checkout of https://github.com/qoli/WindowsAgent (git clone if needed) and read AGENTS.md.";

    internal static IReadOnlyList<string> Hosts(
        IReadOnlyList<string> lanEndpoints, string? tailscaleIpv4, string? tailscaleIpv6)
    {
        var hosts = new List<string>();
        foreach (var endpoint in lanEndpoints)
        {
            if (Uri.TryCreate(endpoint, UriKind.Absolute, out var uri) &&
                uri.Scheme == Uri.UriSchemeHttp && uri.Port == 8787)
                AddHost(hosts, uri.Host.Trim('[', ']'));
        }
        AddHost(hosts, tailscaleIpv4);
        AddHost(hosts, tailscaleIpv6);
        return hosts;
    }

    internal static string Build(string host)
    {
        var ip = IPAddress.Parse(host);
        var endpoint = new IPEndPoint(ip, 8787);
        return $"""
            {Checkout}
            Connect to http://{endpoint} using the repository's use-windows-pc Skill. Check the local PC configuration, health, a fresh capture and read-only execution. Report what you verified. Do not deploy or restart anything.
            """;
    }

    internal static string Pair(PairingTicket ticket, bool bonjour, bool installed)
    {
        var operation = installed ? "repair" : "install";
        var route = bonjour
            ? $"Use Bonjour to find WindowsAgent-{ticket.Pin[..12]}. If discovery is unavailable, the direct endpoint is {ticket.Address}."
            : $"Use the direct endpoint {ticket.Address}. Bonjour is unavailable.";
        return $"""
            {Checkout}
            Follow deploy-windowsagent-runtime to build the reviewed revision and {operation} the runtime on this PC. {route}
            Public TLS SHA-256 pin {ticket.Pin}
            Invitation expires at Unix time {ticket.Expires}.
            Show me the revision and comparison code so I can approve locally on the PC. Do not request SFTP unless separately authorized. Verify the result after setup.
            """;
    }

    private static void AddHost(List<string> hosts, string? value)
    {
        if (IPAddress.TryParse(value, out var ip) && !hosts.Contains(ip.ToString()))
            hosts.Add(ip.ToString());
    }
}
