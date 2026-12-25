using System.Globalization;
using System.Runtime.InteropServices;
using System.Text;
using ScreenParser.DirectML;

internal static class Program
{
    // Only Navshift writes requests. Replies are single ASCII records, never screenshots.
    static int Main(string[] args)
    {
        if (args is ["--gamepad-owner", var parent] && int.TryParse(parent, out var pid) && OperatingSystem.IsWindows())
            return GamepadOwner.RunLease(pid);
        var verifyPackage = args is ["--verify-package"];
        if (args.Length != 0 && !verifyPackage) return 2;
        CultureInfo.CurrentCulture = CultureInfo.InvariantCulture;
        YoloDetector? detector = null;
        try
        {
            if (verifyPackage)
            {
                var (config, _) = ValidateModel(requireBundled: true);
                Console.WriteLine($"OK {config.Model.ArtifactId} {config.Model.Sha256} {config.Inference.Device}");
                return 0;
            }
            if (!SetProcessDpiAwarenessContext(new IntPtr(-4))) throw new ContractException("DPI setup failed");
            while (Console.ReadLine() is { } line)
            {
                var fields = line.Split(' ');
                if (fields.Length != 3 || !ulong.TryParse(fields[0], out var id) ||
                    !int.TryParse(fields[1], out var width) || !int.TryParse(fields[2], out var height) ||
                    width != GetSystemMetrics(0) || height != GetSystemMetrics(1) ||
                    width is < 1 or > 16384 || height is < 1 or > 16384)
                    throw new ContractException("Display changed, scan again");
                var frame = Capture(width, height);
                detector ??= Load();
                var result = detector.Infer(frame);
                var reply = new StringBuilder($"OK {id} {width} {height} {result.Detections.Count}");
                foreach (var d in result.Detections)
                    reply.Append($" {d.ClassId} {d.Confidence} {d.Box.Left} {d.Box.Top} {d.Box.Right} {d.Box.Bottom}");
                Console.WriteLine(reply);
            }
            return 0;
        }
        catch (Exception ex)
        {
            Console.WriteLine("ERR " + ex.Message.ReplaceLineEndings(" "));
            return 1;
        }
        finally { detector?.Dispose(); }
    }

    static YoloDetector Load()
    {
        var (config, path) = ValidateModel(requireBundled: false);
        return new YoloDetector(path, config);
    }

    static (RuntimeConfig, string) ValidateModel(bool requireBundled)
    {
        var config = RuntimeConfig.Load(Path.Combine(AppContext.BaseDirectory, "screenparser.json"));
        const string digest = "8f22b0a224571076a2c9631649fbe2f54e0d07ae2682a9be03c665cf9396d055";
        if (config.TargetExecutable != "navshift.exe" || config.Model.Sha256 != digest || config.Model.Labels.Count != 55)
            throw new ContractException("ScreenParser manifest mismatch");
        var path = Path.Combine(AppContext.BaseDirectory, config.Model.Filename);
        if (!requireBundled && !File.Exists(path))
            path = Path.Combine(Environment.GetFolderPath(Environment.SpecialFolder.LocalApplicationData),
                "gameGuide", "windows-capture-agent", "screenparser", "models", config.Model.ArtifactId, config.Model.Filename);
        RuntimeConfig.ValidateModel(path, config.Model);
        return (config, path);
    }

    [StructLayout(LayoutKind.Sequential)]
    struct BitmapHeader
    {
        public uint size;
        public int width, height;
        public ushort planes, bitCount;
        public uint compression, sizeImage;
        public int xPels, yPels;
        public uint used, important;
    }

    static CapturedFrame Capture(int width, int height)
    {
        var screen = GetDC(0);
        if (screen == 0) throw new ContractException("Desktop unavailable");
        nint dc = 0, bitmap = 0, previous = 0;
        try
        {
            dc = CreateCompatibleDC(screen);
            var info = new BitmapHeader { size = 40, width = width, height = -height, planes = 1, bitCount = 32 };
            bitmap = CreateDIBSection(screen, ref info, 0, out var pixels, 0, 0);
            if (dc == 0 || bitmap == 0 || pixels == 0 || (previous = SelectObject(dc, bitmap)) == 0 ||
                !BitBlt(dc, 0, 0, width, height, screen, 0, 0, 0x40CC0020) || !GdiFlush())
                throw new ContractException("Desktop capture failed");
            var bytes = new byte[checked(width * height * 4)];
            Marshal.Copy(pixels, bytes, 0, bytes.Length);
            var rgb = new byte[width * height * 3];
            for (int i = 0, j = 0; i < bytes.Length; i += 4)
            {
                rgb[j++] = bytes[i + 2];
                rgb[j++] = bytes[i + 1];
                rgb[j++] = bytes[i];
            }
            return new CapturedFrame(width, height, rgb, Convert.ToHexString(System.Security.Cryptography.SHA256.HashData(rgb)).ToLowerInvariant());
        }
        finally
        {
            if (previous != 0) SelectObject(dc, previous);
            if (bitmap != 0) DeleteObject(bitmap);
            if (dc != 0) DeleteDC(dc);
            ReleaseDC(0, screen);
        }
    }

    [DllImport("user32")] static extern bool SetProcessDpiAwarenessContext(nint context);
    [DllImport("user32")] static extern int GetSystemMetrics(int index);
    [DllImport("user32")] static extern nint GetDC(nint hwnd);
    [DllImport("user32")] static extern int ReleaseDC(nint hwnd, nint dc);
    [DllImport("gdi32")] static extern nint CreateCompatibleDC(nint dc);
    [DllImport("gdi32")] static extern bool DeleteDC(nint dc);
    [DllImport("gdi32")] static extern nint CreateDIBSection(nint dc, ref BitmapHeader info, uint usage, out nint bits, nint section, uint offset);
    [DllImport("gdi32")] static extern nint SelectObject(nint dc, nint obj);
    [DllImport("gdi32")] static extern bool DeleteObject(nint obj);
    [DllImport("gdi32")] static extern bool BitBlt(nint dest, int x, int y, int w, int h, nint src, int sx, int sy, uint op);
    [DllImport("gdi32")] static extern bool GdiFlush();
}
