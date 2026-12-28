using System.Diagnostics;
using System.Security.Cryptography;
using System.Text;
using System.Text.Json;
using System.Text.Json.Serialization;

namespace PpOcr.DirectML;

// The Rule compiler sends a bounded register program. Neither backend
// interprets file paths, source text, identifiers or compiler options.
internal sealed class FxException(string message, Exception inner) : Exception(message, inner);

internal readonly record struct FxOp(string Op, int A, int B);
internal sealed record FxPass(string Key, string Name, string Backend, string SourceHash, FxOp[] Code, int[] Output)
{
    internal static FxPass Parse(JsonElement value)
    {
        Contract.RequireObject(value, "FX pass");
        string[] fields = ["filter", "backend", "sourceSha256", "code", "output"];
        if (value.TryGetProperty("parameters", out var parameters))
        {
            fields = [.. fields, "parameters"];
            var keys = new HashSet<string>();
            foreach (var property in Contract.RequireObject(parameters, "parameters").EnumerateObject())
            {
                if (!keys.Add(property.Name) || keys.Count > 16 || property.Name.Length is < 1 or > 32 ||
                    !(char.IsAsciiLetter(property.Name[0]) || property.Name[0] == '_') ||
                    property.Name.Any(c => !char.IsAsciiLetterOrDigit(c) && c != '_') ||
                    !property.Value.TryGetInt32(out var number) || number is < -65535 or > 65535)
                    throw new ContractException("invalid FX parameter");
            }
        }
        Contract.RequireProperties(value, "FX pass", fields);
        var name = Contract.RequireString(value, "filter");
        if (name.Length is < 4 or > 66 || !name.EndsWith(".fx", StringComparison.Ordinal) ||
            !char.IsAsciiLetterLower(name[0]) ||
            name[..^3].Any(c => !char.IsAsciiLetterLower(c) && !char.IsAsciiDigit(c) && c != '_' && c != '-'))
            throw new ContractException("invalid FX filename");
        var backend = Contract.RequireString(value, "backend");
        if (backend is not ("cpu" or "d3d11"))
            throw new ContractException("FX backend must be cpu or d3d11");
        var source = Contract.RequireSha256(Contract.RequireString(value, "sourceSha256"), "sourceSha256");
        var code = value.GetProperty("code");
        if (code.ValueKind != JsonValueKind.Array || code.GetArrayLength() is < 1 or > 96)
            throw new ContractException("FX requires 1..96 operations");
        var ops = new List<FxOp>();
        var ranges = new List<Bounds>();
        foreach (var item in code.EnumerateArray())
        {
            Contract.RequireProperties(Contract.RequireObject(item, "instruction"), "instruction", "op", "a", "b");
            var op = Contract.RequireString(item, "op");
            int a = Contract.RequireInt(item, "a"), b = Contract.RequireInt(item, "b");
            bool valid = op switch
            {
                "r" or "g" or "b" => a is >= -2 and <= 2 && b is >= -2 and <= 2,
                "percentile" => a is >= 1 and <= 100 && b == 0,
                "const" => a is >= -65535 and <= 65535 && b == 0,
                "+" or "-" or "*" or "/" or "min" or "max" => a >= 0 && b >= 0 && a < ops.Count && b < ops.Count,
                _ => false
            };
            if (!valid) throw new ContractException($"invalid FX instruction {ops.Count}");
            ranges.Add(Bounds.Check(op, a, b, ranges));
            ops.Add(new FxOp(op, a, b));
        }
        var output = value.GetProperty("output");
        if (output.ValueKind != JsonValueKind.Array || output.GetArrayLength() != 3)
            throw new ContractException("FX requires three output registers");
        var channels = output.EnumerateArray().Select(v => v.GetInt32()).ToArray();
        if (channels.Any(r => r < 0 || r >= ops.Count)) throw new ContractException("invalid FX output register");
        return new FxPass(FxPlan.Hash(value), name, backend, source, ops.ToArray(), channels);
    }

    // Validate the wire program independently of the Rule compiler. Both
    // execution backends use signed 32-bit math and division toward zero.
    private readonly record struct Bounds(long Low, long High)
    {
        internal static Bounds Check(string op, int a, int b, List<Bounds> registers)
        {
            if (op == "const") return new(a, a);
            if (op is "r" or "g" or "b" or "percentile") return new(0, 255);
            var (l, h) = registers[a];
            var (u, v) = registers[b];
            Bounds result = op switch
            {
                "min" => new(Math.Min(l, u), Math.Min(h, v)),
                "max" => new(Math.Max(l, u), Math.Max(h, v)),
                "+" => new(l + u, h + v),
                "-" => new(l - v, h - u),
                "*" => new(Math.Min(Math.Min(l * u, l * v), Math.Min(h * u, h * v)),
                           Math.Max(Math.Max(l * u, l * v), Math.Max(h * u, h * v))),
                "/" when u > 0 => new(Math.Min(l / u, l / v), Math.Max(h / u, h / v)),
                _ => throw new ContractException("FX divisor must be positive")
            };
            if (result.Low < int.MinValue || result.High > int.MaxValue)
                throw new ContractException("FX arithmetic may overflow");
            return result;
        }
    }
}

internal sealed record FxPlan(string HashKey, FxPass[] Detection, FxPass[] Recognition)
{
    internal static string Hash(JsonElement value) =>
        Convert.ToHexString(SHA256.HashData(Encoding.UTF8.GetBytes(value.GetRawText()))).ToLowerInvariant();

    internal static FxPlan Parse(JsonElement value, bool regions)
    {
        try { return ParseCore(value, regions); }
        catch (Exception ex) { throw new FxException("Invalid preprocessing plan: " + ex.Message, ex); }
    }

    private static FxPlan ParseCore(JsonElement value, bool regions)
    {
        Contract.RequireProperties(Contract.RequireObject(value, "preprocessing"), "preprocessing", "version", "detection", "recognition");
        if (Contract.RequireInt(value, "version") != 1) throw new ContractException("unsupported FX version");
        FxPass[] Stage(string name)
        {
            var items = value.GetProperty(name);
            if (items.ValueKind != JsonValueKind.Array || items.GetArrayLength() > 3)
                throw new ContractException($"FX {name} exceeds 3 passes");
            return items.EnumerateArray().Select(FxPass.Parse).ToArray();
        }
        var detection = Stage("detection");
        var recognition = Stage("recognition");
        if ((!regions && detection.Length != 0) || detection.Length + recognition.Length == 0)
            throw new ContractException("invalid FX stages for this pipeline");
        return new FxPlan(Hash(value), detection, recognition);
    }
}

internal sealed record FxPassEvidence(string filter, string backend, string sourceSha256,
    string outputSha256, int images, double elapsedMs);

internal sealed class FxEvidence(string hash)
{
    public string planSha256 { get; } = hash;
    public List<FxPassEvidence> detection { get; } = [];
    public List<FxPassEvidence> recognition { get; } = [];
}

internal sealed record WorkerEvidence(string artifactId, string capturedAt, int width, int height, string rgbSha256,
    [property: JsonIgnore(Condition = JsonIgnoreCondition.WhenWritingNull)] FxEvidence? preprocessing);

internal interface IFxKernel : IDisposable
{
    void Execute(CapturedRegion[] batch, byte[][] outputs);
}

// One instance per serial worker. No global GPU state or retained captures.
internal sealed class ImageFx : IDisposable
{
    private const int MaxCachedKernels = 32;
    private readonly Dictionary<string, IFxKernel> kernels = new();
    private readonly Queue<string> insertionOrder = new();
    private D3D11Fx? gpu;

    private IFxKernel GetKernel(FxPass pass)
    {
        if (kernels.TryGetValue(pass.Key, out var existing)) return existing;
        IFxKernel kernel = pass.Backend switch
        {
            "cpu" => new CpuFx(pass),
            "d3d11" => (gpu ??= new D3D11Fx()).Compile(pass),
            _ => throw new ContractException("unsupported FX backend")
        };
        if (kernels.Count >= MaxCachedKernels)
        {
            var oldest = insertionOrder.Dequeue();
            kernels[oldest].Dispose();
            kernels.Remove(oldest);
        }
        insertionOrder.Enqueue(pass.Key);
        kernels.Add(pass.Key, kernel);
        return kernel;
    }

    // Rectified lines share one dispatch and one readback per GPU pass.
    // Each pass sees only its own image, including statistics and edge sampling.
    internal CapturedRegion[] Apply(CapturedRegion[] batch, FxPass[] passes, List<FxPassEvidence> evidence)
    {
        if (batch.Length > 64 || batch.Any(r => r.Width < 1 || r.Height < 1 ||
            (long)r.Width * r.Height > 262144 || r.Rgb.Length != r.Width * r.Height * 3) ||
            batch.Sum(r => r.Width * r.Height) > 64 * 480 * 48)
            throw new ContractException("FX batch exceeds image bounds");
        foreach (var pass in passes)
        {
            var timer = Stopwatch.StartNew();
            var outputs = batch.Select(r => new byte[r.Rgb.Length]).ToArray();
            try
            {
                var kernel = GetKernel(pass);
                if (batch.Length > 0) kernel.Execute(batch, outputs);
            }
            catch (Exception ex)
            {
                throw new FxException($"FX {pass.Name} ({pass.Backend}) failed: {ex.Message}", ex);
            }
            batch = batch.Select((r, i) => new CapturedRegion(r.Width, r.Height, outputs[i],
                Convert.ToHexString(SHA256.HashData(outputs[i])).ToLowerInvariant())).ToArray();
            string outputHash;
            if (batch.Length == 1)
            {
                outputHash = batch[0].RgbSha256;
            }
            else
            {
                using var digest = IncrementalHash.CreateHash(HashAlgorithmName.SHA256);
                foreach (var region in batch) digest.AppendData(region.Rgb);
                outputHash = Convert.ToHexString(digest.GetHashAndReset()).ToLowerInvariant();
            }
            evidence.Add(new FxPassEvidence(pass.Name, pass.Backend, pass.SourceHash,
                outputHash, batch.Length, Math.Round(timer.Elapsed.TotalMilliseconds, 3)));
        }
        return batch;
    }

    // The same bounded histogram supplies integer constants to both kernels.
    internal static int[] Percentiles(byte[] pixels)
    {
        Span<int> bins = stackalloc int[256];
        bins.Clear();
        for (int i = 0; i < pixels.Length; i += 3)
            bins[(77 * pixels[i] + 150 * pixels[i + 1] + 29 * pixels[i + 2]) >> 8]++;
        var result = new int[101];
        int q = 1, sum = 0;
        for (int i = 0; i < bins.Length; i++)
        {
            sum += bins[i];
            while (q <= 100 && sum * 300 >= pixels.Length * q) result[q++] = i;
        }
        return result;
    }

    public void Dispose()
    {
        foreach (var kernel in kernels.Values) kernel.Dispose();
        kernels.Clear();
        gpu?.Dispose();
    }
}
