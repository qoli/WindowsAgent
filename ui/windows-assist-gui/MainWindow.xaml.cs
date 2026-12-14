using System.Collections.ObjectModel;
using System.Runtime.InteropServices;
using Microsoft.UI.Xaml;
using Microsoft.UI.Xaml.Controls;
using Windows.ApplicationModel.DataTransfer;
using WindowsAgent.AssistGui.Backend;

namespace WindowsAgent.AssistGui;

public sealed partial class MainWindow : Window
{
    private const int InitialWidth = 720;
    private const int InitialHeight = 640;
    private readonly BackendClient _backend = new();
    private readonly SessionLog _log;
    private readonly ObservableCollection<string> _progress = [];
    private readonly ObservableCollection<string> _setupHosts = [];
    private AgentSnapshot? _snapshot;
    private bool _operationActive;
    private PairingClient? _pairing;
    private string? _invitation;
    private bool _loaded;
    private bool _allowClose;

    internal MainWindow(SessionLog log)
    {
        _log = log;
        InitializeComponent();
        ExtendsContentIntoTitleBar = true;
        SetTitleBar(AppTitleBar);
        ResizeToEffectivePixels(InitialWidth, InitialHeight);
        AppWindow.Closing += (_, args) =>
        {
            if (_pairing?.Cancellable == true)
            {
                _pairing.Cancel();
            }
            else if (_operationActive && !_allowClose)
            {
                args.Cancel = true;
                _log.Warning("window-close-blocked", new { reason = "operation-active" });
                ShowNotice(InfoBarSeverity.Warning, "Wait for the current WindowsAgent operation to finish before closing AssistGUI.");
                return;
            }

            _log.Info("session-closing");
        };
        ProgressItems.ItemsSource = _progress;
        SetupHostComboBox.ItemsSource = _setupHosts;
        Root.Loaded += Root_Loaded;
        RefreshControls();
    }

    private void ResizeToEffectivePixels(int width, int height)
    {
        var windowHandle = WinRT.Interop.WindowNative.GetWindowHandle(this);
        var dpi = GetDpiForWindow(windowHandle);
        AppWindow.Resize(new Windows.Graphics.SizeInt32(
            checked((int)Math.Round(width * dpi / 96.0)),
            checked((int)Math.Round(height * dpi / 96.0))));
    }

    [DllImport("user32.dll")]
    private static extern uint GetDpiForWindow(IntPtr windowHandle);

    private async void Root_Loaded(object sender, RoutedEventArgs e)
    {
        if (_loaded)
        {
            return;
        }

        _loaded = true;
        await RunCommandAsync(BackendCommands.Inspect, null, "Checking WindowsAgent status");
    }

    private async void PairButton_Click(object sender, RoutedEventArgs e)
    {
        if (_operationActive || PairHost.SelectedItem is not string host) return;
        var pairing = new PairingClient(host);
        _pairing = pairing;
        _operationActive = true;
        NoticeBar.IsOpen = false;
        PairStatus.Text = "Opening one setup connection…";
        RefreshControls();
        try
        {
            await pairing.RunAsync(HandlePairingEvent);
        }
        catch (Exception exception)
        {
            // Never echo pins, comparison codes or peer-controlled data to the session log.
            _log.Warning("setup-ended", new { exceptionType = exception.GetType().Name });
            ShowNotice(InfoBarSeverity.Error, $"Setup ended. {exception.Message} Check status before trying again.");
            return;
        }
        finally
        {
            _pairing = null;
            _invitation = null;
            ApprovalCode.Text = string.Empty;
            PairStatus.Text = string.Empty;
            _operationActive = false;
            RefreshControls();
        }
        if (pairing.Cancelled)
        {
            ShowNotice(InfoBarSeverity.Informational, "Setup closed.");
            return;
        }
        await RunCommandAsync(BackendCommands.Inspect, null, "Checking WindowsAgent status");
        if (!NoticeBar.IsOpen)
            ShowNotice(InfoBarSeverity.Success, "Setup completed. Verify the connection in your Harness.");
    }

    private void HandlePairingEvent(PairingEvent change)
    {
        _log.Info("setup-progress", new { phase = change.Event, bonjour = change.Bonjour });
        switch (change.Event)
        {
            case "listening":
                var ticket = change.Ticket!;
                _invitation = HarnessSetupPrompt.Pair(ticket, change.Bonjour == true, _snapshot?.Installed == true);
                var discovery = change.Bonjour == true
                    ? $"Bonjour · WindowsAgent-{ticket.Pin[..12]}"
                    : "Bonjour unavailable · Use the direct address";
                var expiry = DateTimeOffset.FromUnixTimeSeconds(ticket.Expires).ToLocalTime();
                PairStatus.Text = $"{discovery}\n{ticket.Address} · Expires at {expiry:T}\nPaste the pairing prompt into your trusted Harness.";
                break;
            case "approval":
                _invitation = null;
                PairStatus.Text = $"{Capitalize(change.Operation!)} requested · {change.Version}";
                ApprovalWarning.Text = "Confirm the build and enter the code from your Harness within 3 minutes. " +
                    "This runs the supplied programs as administrator and exposes unauthenticated HTTP control on port 8787. " +
                    "Use a trusted network only. " +
                    (change.Operation == "repair" ? "Repair interrupts active work. " : "WindowsAgent starts at sign-in. ") +
                    (change.EnableSftp == true ? "This also enables unauthenticated SFTP file access on port 2022." : "No new SFTP service requested.");
                break;
            case "applying":
                PairStatus.Text = "Build verified. Confirm the Windows elevation prompt to continue.";
                break;
        }
        RefreshControls();
    }

    private void CancelPairButton_Click(object sender, RoutedEventArgs e)
    {
        _pairing?.Cancel();
        _invitation = null;
        PairStatus.Text = "Closing setup…";
        RefreshControls();
    }

    private void ApprovalCode_TextChanged(object sender, TextChangedEventArgs e) => RefreshControls();

    private void ApproveButton_Click(object sender, RoutedEventArgs e)
    {
        if (_pairing?.AwaitingCode != true) return;
        try
        {
            _pairing.Approve(ApprovalCode.Text.Trim());
            PairStatus.Text = "Checking code and receiving the build…";
        }
        catch (Exception)
        {
            ShowNotice(InfoBarSeverity.Error, "Unable to confirm setup. Check the session status.");
        }
        ApprovalCode.Text = string.Empty;
        RefreshControls();
    }

    private void CopyPairButton_Click(object sender, RoutedEventArgs e)
    {
        if (_invitation is not null) CopyPrompt(_invitation);
    }

    private async void StartRuntimeMenuItem_Click(object sender, RoutedEventArgs e)
    {
        await RunCommandAsync(BackendCommands.Start, null, "Starting WindowsAgent");
    }

    private async void StopRuntimeMenuItem_Click(object sender, RoutedEventArgs e)
    {
        if (!await ConfirmAsync(
                "Stop WindowsAgent?",
                "This stops all installed WindowsAgent runtime processes, including Tailscale access. The installation, Scheduled Tasks, settings, and user data are preserved. A remote connection may be interrupted.",
                "Stop WindowsAgent"))
        {
            _log.Info("command-cancelled", new { command = BackendCommands.Stop });
            return;
        }

        await RunCommandAsync(BackendCommands.Stop, null, "Stopping WindowsAgent");
    }

    private async void ConnectTailscaleButton_Click(object sender, RoutedEventArgs e)
    {
        var authKey = EmptyToNull(AuthKeyBox.Password);
        if (authKey is null)
        {
            ShowError("AUTH_KEY_REQUIRED", "Enter a Tailscale auth key before connecting.", null);
            return;
        }

        await RunCommandAsync(
            BackendCommands.StartTailscale,
            new BackendSettings(TailscaleAuthKey: authKey),
            "Connecting Tailscale");
    }

    private async void DisconnectTailscaleButton_Click(object sender, RoutedEventArgs e) =>
        await RunCommandAsync(BackendCommands.StopTailscale, null, "Disconnecting Tailscale");

    private async void RefreshButton_Click(object sender, RoutedEventArgs e) =>
        await RunCommandAsync(BackendCommands.Inspect, null, "Refreshing WindowsAgent status");

    private void AuthKeyBox_PasswordChanged(object sender, RoutedEventArgs e) => RefreshControls();

    private void SetupHostComboBox_SelectionChanged(object sender, SelectionChangedEventArgs e) => RefreshControls();

    private void CopySetupPromptButton_Click(object sender, RoutedEventArgs e)
    {
        if (_snapshot?.Installed != true || SetupHostComboBox.SelectedItem is not string host)
        {
            return;
        }

        CopyPrompt(HarnessSetupPrompt.Build(host));
    }

    private void CopyPrompt(string prompt)
    {
        try
        {
            var package = new DataPackage();
            package.SetText(prompt);
            Clipboard.SetContent(package);
            Clipboard.Flush();
            ShowNotice(InfoBarSeverity.Success, "Prompt copied. Paste it into your Harness.");
        }
        catch (Exception)
        {
            ShowNotice(InfoBarSeverity.Error, "Could not copy the prompt. Check clipboard access and try again.");
        }
    }

    private async Task RunCommandAsync(string command, BackendSettings? settings, string title)
    {
        if (_operationActive)
        {
            return;
        }

        var showOperationOverlay = command != BackendCommands.Inspect;
        _operationActive = true;
        NoticeBar.IsOpen = false;
        _progress.Clear();
        OperationTitle.Text = title;
        OperationProgress.IsActive = showOperationOverlay;
        OperationOverlay.Visibility = showOperationOverlay ? Visibility.Visible : Visibility.Collapsed;
        RefreshControls();

        try
        {
            var request = BackendRequest.Create(command, settings);
            _log.Info("command-start", new
            {
                requestId = request.RequestId,
                command,
                authKeyProvided = !string.IsNullOrWhiteSpace(settings?.TailscaleAuthKey),
            });
            var execution = _backend.ExecuteAsync(request, HandleBackendEvent);
            if (!string.IsNullOrWhiteSpace(settings?.TailscaleAuthKey))
            {
                // The secret has been handed to the stdin-only backend request;
                // do not retain it in the visible control for the operation's
                // remaining lifetime or after a backend failure.
                AuthKeyBox.Password = string.Empty;
            }

            var result = await execution;
            if (result.Snapshot is not null)
            {
                ApplySnapshot(result.Snapshot);
            }

            _log.Info("command-result", new
            {
                requestId = request.RequestId,
                command,
                result.Message,
                result.CloseGui,
                snapshot = result.Snapshot is null ? null : SnapshotSummary(result.Snapshot),
            });

            if (command != BackendCommands.Inspect)
            {
                ShowNotice(InfoBarSeverity.Success, result.Message);
            }
            if (result.CloseGui)
            {
                _allowClose = true;
                Application.Current.Exit();
                return;
            }
        }
        catch (BackendOperationException exception)
        {
            ShowError(exception.Code, exception.Message, exception.Details, exception);
        }
        catch (BackendProtocolException exception)
        {
            ShowError("BACKEND_PROTOCOL_ERROR", exception.Message, null, exception);
        }
        catch (OperationCanceledException exception)
        {
            ShowError("OPERATION_CANCELLED", "The operation was cancelled.", null, exception);
        }
        catch (Exception exception)
        {
            ShowError("GUI_OPERATION_FAILED", exception.Message, null, exception);
        }
        finally
        {
            _operationActive = false;
            OperationProgress.IsActive = false;
            OperationOverlay.Visibility = Visibility.Collapsed;
            RefreshControls();
        }
    }

    private void HandleBackendEvent(BackendEvent backendEvent)
    {
        switch (backendEvent)
        {
            case ProgressEvent progress:
                _log.Info("backend-progress", new
                {
                    requestId = progress.RequestId,
                    progress.Sequence,
                    progress.Phase,
                    progress.Message,
                });
                break;
            case SnapshotEvent snapshot:
                _log.Info("backend-snapshot", new
                {
                    requestId = snapshot.RequestId,
                    snapshot.Sequence,
                    snapshot = SnapshotSummary(snapshot.Snapshot),
                });
                break;
        }

        DispatcherQueue.TryEnqueue(() =>
        {
            switch (backendEvent)
            {
                case ProgressEvent progress:
                    _progress.Add($"{progress.Phase}: {progress.Message}");
                    break;
                case SnapshotEvent snapshot:
                    ApplySnapshot(snapshot.Snapshot);
                    break;
            }
        });
    }

    private void ApplySnapshot(AgentSnapshot snapshot)
    {
        var selectedHost = SetupHostComboBox.SelectedItem as string;
        _snapshot = snapshot;
        VersionValue.Text = snapshot.Version ?? "—";
        var selectedLan = PairHost.SelectedItem as string;
        PairHost.ItemsSource = snapshot.PairingHosts;
        PairHost.SelectedItem = selectedLan is not null && snapshot.PairingHosts.Contains(selectedLan)
            ? selectedLan
            : snapshot.PairingHosts.Count == 1 ? snapshot.PairingHosts[0] : null;
        SetupHint.Text = snapshot.PairingHosts.Count == 0
            ? "No private IPv4 address found. Connect to a trusted LAN and refresh."
            : "For installation or recovery, allow one connection on a trusted LAN. Bonjour advertises setup for up to 10 minutes.";
        WatchdogValue.Text = snapshot.Watchdog.Progress == "UNAVAILABLE"
            ? "Unavailable"
            : !snapshot.Watchdog.Installed ? "Not installed"
            : $"{snapshot.Watchdog.Progress} · {(snapshot.Watchdog.StartAtSignIn ? "Starts at sign-in" : "Manual start")}";
        LanEndpointsValue.Text = snapshot.LanEndpoints.Count == 0
            ? "None detected"
            : string.Join(Environment.NewLine, snapshot.LanEndpoints);
        TailscaleStatusValue.Text = Capitalize(snapshot.Tailscale.Status);

        var addresses = new[] { snapshot.Tailscale.Ipv4, snapshot.Tailscale.Ipv6 }
            .Where(value => !string.IsNullOrWhiteSpace(value));
        var addressText = string.Join(Environment.NewLine, addresses);
        TailscaleAddressesValue.Text = string.IsNullOrEmpty(addressText) ? "No Tailscale addresses" : addressText;
        _setupHosts.Clear();
        foreach (var host in HarnessSetupPrompt.Hosts(
                     snapshot.LanEndpoints,
                     snapshot.Tailscale.Ipv4,
                     snapshot.Tailscale.Ipv6))
        {
            _setupHosts.Add(host);
        }
        SetupHostComboBox.SelectedItem = selectedHost is not null && _setupHosts.Contains(selectedHost)
            ? selectedHost
            : _setupHosts.FirstOrDefault();
        RefreshControls();
    }

    private void RefreshControls()
    {
        var installed = _snapshot?.Installed == true;
        var watchdogRunning = _snapshot?.Watchdog.Running == true;
        var captureRunning = _snapshot?.Capture.Running == true;
        var tailscaleRunning = _snapshot is not null && _snapshot.Tailscale.Status is "starting" or "online" or "stopping";
        var enabled = !_operationActive;
        var pairing = _pairing is not null;
        PairHost.IsEnabled = enabled && _snapshot?.PairingHosts.Count > 0;
        PairButton.Visibility = pairing ? Visibility.Collapsed : Visibility.Visible;
        PairButton.IsEnabled = enabled && PairHost.SelectedItem is string;
        PairStatus.Visibility = pairing ? Visibility.Visible : Visibility.Collapsed;
        CancelPairButton.Visibility = _pairing?.Cancellable == true ? Visibility.Visible : Visibility.Collapsed;
        CopyPairButton.Visibility = _invitation is not null ? Visibility.Visible : Visibility.Collapsed;
        ApprovalPanel.Visibility = _pairing?.AwaitingCode == true ? Visibility.Visible : Visibility.Collapsed;
        ApproveButton.IsEnabled = _pairing?.AwaitingCode == true && PairingClient.ValidCode(ApprovalCode.Text.Trim());

        RuntimeStatusValue.Text = _snapshot is null ? "Checking…" : captureRunning
            ? "Online" : installed ? "Offline" : "Not installed";
        RuntimeMenuButton.IsEnabled = enabled && installed;
        StartRuntimeMenuItem.IsEnabled = enabled && installed && !watchdogRunning;
        StartRuntimeMenuItem.Visibility = installed && !watchdogRunning ? Visibility.Visible : Visibility.Collapsed;
        StopRuntimeMenuItem.IsEnabled = enabled && installed;
        StopRuntimeMenuItem.Visibility = installed ? Visibility.Visible : Visibility.Collapsed;
        AuthKeyBox.IsEnabled = enabled && installed;
        ConnectTailscaleButton.IsEnabled = enabled && installed && !string.IsNullOrWhiteSpace(AuthKeyBox.Password);
        DisconnectTailscaleButton.IsEnabled = enabled && installed && tailscaleRunning;
        TailscaleDisconnectedPanel.Visibility = installed && !tailscaleRunning ? Visibility.Visible : Visibility.Collapsed;
        TailscaleConnectedPanel.Visibility = installed && tailscaleRunning ? Visibility.Visible : Visibility.Collapsed;
        SetupHostComboBox.IsEnabled = enabled && installed && _setupHosts.Count > 0;
        CopySetupPromptButton.IsEnabled = enabled && installed && captureRunning && SetupHostComboBox.SelectedItem is string;
        RefreshButton.IsEnabled = enabled;
    }

    private async Task<bool> ConfirmAsync(string title, string content, string primaryText)
    {
        var dialog = new ContentDialog
        {
            XamlRoot = Root.XamlRoot,
            Title = title,
            Content = content,
            PrimaryButtonText = primaryText,
            CloseButtonText = "Cancel",
            DefaultButton = ContentDialogButton.Close,
        };

        return await dialog.ShowAsync() == ContentDialogResult.Primary;
    }

    private void ShowError(string code, string message, string? details, Exception? exception = null)
    {
        _log.Error("operation-error", code, message, details, exception);
        var fullMessage = string.IsNullOrWhiteSpace(details)
            ? $"{code}: {message}"
            : $"{code}: {message}{Environment.NewLine}{details}";
        ShowNotice(InfoBarSeverity.Error, fullMessage);
    }

    private void ShowNotice(InfoBarSeverity severity, string message)
    {
        NoticeBar.Severity = severity;
        NoticeBar.Message = message;
        NoticeBar.IsOpen = true;
    }

    private static string? EmptyToNull(string value) => string.IsNullOrWhiteSpace(value) ? null : value;

    private static object SnapshotSummary(AgentSnapshot snapshot) => new
    {
        snapshot.Installed,
        snapshot.Version,
        captureRunning = snapshot.Capture.Running,
        watchdogInstalled = snapshot.Watchdog.Installed,
        watchdogRunning = snapshot.Watchdog.Running,
        snapshot.Watchdog.StartAtSignIn,
        lanEndpointCount = snapshot.LanEndpoints.Count,
        tailscaleStatus = snapshot.Tailscale.Status,
        tailscaleIpv4Assigned = !string.IsNullOrWhiteSpace(snapshot.Tailscale.Ipv4),
        tailscaleIpv6Assigned = !string.IsNullOrWhiteSpace(snapshot.Tailscale.Ipv6),
    };

    private static string Capitalize(string value) =>
        value.Length == 0 ? value : char.ToUpperInvariant(value[0]) + value[1..];
}
