using System.Text.Json;
using WindowsAgent.AssistGui;
using WindowsAgent.AssistGui.Backend;

var hosts = HarnessSetupPrompt.Hosts(
    ["http://192.168.1.20:8787", "http://[fd7a:115c:a1e0::1]:8787"],
    "100.64.0.20",
    "fd7a:115c:a1e0::1");
Require(hosts.SequenceEqual(["192.168.1.20", "fd7a:115c:a1e0::1", "100.64.0.20"]), "host candidates");

var prompt = HarnessSetupPrompt.Build("100.64.0.20");
Require(prompt.Contains("git clone") && prompt.Contains("http://100.64.0.20:8787")
    && prompt.Contains("use-windows-pc") && !prompt.Contains("/releases/"), "checkout prompt");
Require(HarnessSetupPrompt.Build(hosts[1]).Contains("http://[fd7a:115c:a1e0::1]:8787"), "IPv6 endpoint");
Require(HarnessSetupPrompt.Hosts(["https://example.com", "http://fake:8787"], "noise\ncommand", null).Count == 0,
    "reject injected host text");
Require(BackendProtocol.Version == "windows-assist-v2", "connection protocol");
foreach (var command in new[] {"install", "update", "repair", "uninstall", "configure-watchdog"})
    Require(!BackendCommands.IsKnown(command), $"removed command {command}");

var host = "192.168.1.20";
var now = DateTimeOffset.UtcNow.ToUnixTimeSeconds();
var ticket = new PairingTicket($"{host}:12345", new string('a', 64), now + 600);
Require(ticket.ValidFor(host, now) && !ticket.ValidFor("192.168.1.21", now)
    && !ticket.ValidFor(host, now + 600) && !PairingTicket.IsPrivate("127.0.0.1")
    && !PairingTicket.IsPrivate("172.32.0.1") && PairingTicket.IsPrivate("172.31.255.254"), "address binding");
var discovery = HarnessSetupPrompt.Pair(ticket, true, false);
Require(discovery.Contains("Bonjour") && discovery.Contains("WindowsAgent-aaaaaaaaaaaa")
    && discovery.Contains(ticket.Pin) && discovery.Contains(ticket.Address) && discovery.Contains("deploy-windowsagent-runtime")
    && discovery.Contains("install") && !discovery.Contains("/releases/"), "Bonjour pairing prompt");
Require(HarnessSetupPrompt.Pair(ticket, false, true).Contains("repair")
    && HarnessSetupPrompt.Pair(ticket, false, true).Contains("Bonjour is unavailable"), "manual recovery prompt");

var client = new PairingClient(host);
var listening = JsonSerializer.Serialize(new { @event = "listening", ticket, bonjour = false }, BackendProtocol.JsonOptions);
var approval = JsonSerializer.Serialize(new { @event = "approval", operation = "install",
    version = "git-" + new string('1',40), enableSftp = true });
Reject(() => client.Parse(approval));
Reject(() => client.Parse(listening.Replace("12345", "80")));
Require(client.Parse(listening).Bonjour == false, "Bonjour unavailable");
Reject(() => client.Parse(listening));
Reject(() => client.Parse(approval.Replace("install", "update")));
Require(client.Parse(approval).EnableSftp == true && client.AwaitingCode, "SFTP consent");
Require(PairingClient.ValidCode("1234Abcdef01") && !PairingClient.ValidCode("1234Zbcdef01")
    && !PairingClient.ValidCode("1234abcdef01\n"), "manual code format");
Reject(() => client.Parse("""{"event":"applying"}"""));
client.Cancel();
Require(client.Cancelled && !client.Cancellable && !client.AwaitingCode, "cancel before approval");
Reject(() => client.Parse(approval));

static void Reject(Action action)
{
    try { action(); }
    catch (BackendProtocolException) { return; }
    throw new InvalidOperationException("Invalid pairing event accepted");
}

static void Require(bool condition, string label)
{
    if (!condition)
    {
        throw new InvalidOperationException($"AssistGUI Harness setup contract failed: {label}");
    }
}
