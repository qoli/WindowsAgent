using System.Security.Cryptography;
using System.Text;
using System.Text.Json;
using PpOcr.DirectML;

internal static class ImageFxTests
{
    private static void Check(bool ok, string name)
    {
        if (!ok) throw new Exception("FX contract: " + name);
    }

    private static string Hash(byte[] rgb) => Convert.ToHexString(SHA256.HashData(rgb)).ToLowerInvariant();
    private static CapturedRegion Line(params byte[] rgb) => new(rgb.Length / 3, 1, rgb, Hash(rgb));

    private static string Program(string code, string output = "0,0,0", string backend = "cpu") =>
        $$"""
        {"filter":"sample.fx","backend":"{{backend}}","sourceSha256":"{{new string('1', 64)}}",
        "code":[{{code}}],"output":[{{output}}]}
        """;

    private static string Plan(string pass, string detection = "") =>
        $$"""{"version":1,"detection":[{{detection}}],"recognition":[{{pass}}]}""";

    private static FxPlan Parse(string json, bool regions = false)
    {
        using var doc = JsonDocument.Parse(json);
        return FxPlan.Parse(doc.RootElement, regions);
    }

    private static void Invalid(string json)
    {
        try { Parse(json); }
        catch (FxException) { return; }
        throw new Exception("Accepted malformed FX plan " + json);
    }

    public static void Run()
    {
        const string red = """{"op":"r","a":0,"b":0}""";
        const string neighbor = """
            {"op":"r","a":-1,"b":0},{"op":"g","a":1,"b":2},{"op":"percentile","a":100,"b":0}
            """;
        const string arithmetic = """
            {"op":"b","a":0,"b":0},{"op":"const","a":2,"b":0},{"op":"*","a":0,"b":1},
            {"op":"-","a":0,"b":1},{"op":"max","a":1,"b":3},{"op":"/","a":3,"b":1},
            {"op":"+","a":4,"b":1},{"op":"min","a":0,"b":6}
            """;
        string mask = Program(red);
        var sample = Plan(Program(neighbor, "0,1,2"));
        var plan = Parse(sample);
        Check(plan.HashKey == Hash(Encoding.UTF8.GetBytes(sample)), "wire identity");
        using var fx = new ImageFx();
        var a = Line(10, 10, 10, 100, 100, 100, 190, 190, 190);
        var b = Line(5, 5, 5);
        var evidence = new FxEvidence(plan.HashKey);
        var result = fx.Apply([a, b], plan.Recognition, evidence.recognition);
        Check(result[0].Rgb.AsSpan().SequenceEqual(new byte[] { 10,100,190, 10,190,190, 100,190,190 }), "clamped samples");
        Check(result[1].Rgb.SequenceEqual(b.Rgb), "batch isolation");
        Check(Hash(a.Rgb) == a.RgbSha256 && Hash(b.Rgb) == b.RgbSha256, "source immutability");
        Check(evidence.recognition.Single().images == 2 &&
            evidence.recognition.Single().outputSha256 == Hash([.. result[0].Rgb, .. result[1].Rgb]), "ordered batch digest");
        var stats = ImageFx.Percentiles(a.Rgb);
        Check(stats[33] == 10 && stats[34] == 100 && stats[67] == 190, "quantile ranks");
        var calc = Parse(Plan(Program(arithmetic, "2,5,7")));
        var rgb = fx.Apply([Line(0,0,0, 0,0,255)], calc.Recognition, [])[0];
        Check(rgb.Rgb.AsSpan().SequenceEqual(new byte[] { 0,0,0, 255,126,255 }), "arithmetic and clamping");
        var chain = Parse(Plan(Program(neighbor, "0,1,2") + "," + mask));
        var passes = new List<FxPassEvidence>();
        var two = fx.Apply([a], chain.Recognition, passes)[0];
        Check(two.Rgb.AsSpan().SequenceEqual(new byte[] { 10,10,10, 10,10,10, 100,100,100 }) && passes.Count == 2,
            "chain order");
        passes.Clear();
        Check(fx.Apply([], plan.Recognition, passes).Length == 0 && passes.Single().images == 0 &&
            passes.Single().outputSha256 == Hash([]), "no detections");
        try
        {
            fx.Apply(Enumerable.Repeat(a, 65).ToArray(), plan.Recognition, []);
            throw new Exception("accepted oversized FX batch");
        }
        catch (ContractException) { }
        for (int i = 0; i < 40; i++)
        {
            var varied = Parse(Plan(Program($$"""{"op":"const","a":{{i}},"b":0}""")));
            Check(fx.Apply([b], varied.Recognition, [])[0].Rgb.All(v => v == i), "kernel cache key");
        }
        Check(fx.Apply([a], plan.Recognition, [])[0].Rgb.SequenceEqual(result[0].Rgb), "recompile after eviction");
        Check(!JsonSerializer.Serialize(new WorkerEvidence("sample","capture",1,1,b.RgbSha256,null))
                .Contains("preprocessing", StringComparison.Ordinal), "legacy response shape");
        Check(Parse(Plan("", mask), true).Detection.Length == 1, "detection-only regions");
        Invalid(Plan("", mask));
        Invalid(Plan(""));
        Invalid(Plan(mask).Replace("\"version\":1", "\"version\":2"));
        Invalid(Plan(mask.Replace("sample.fx", "../sample.fx")));
        Invalid(Plan(mask.Replace("cpu", "auto")));
        Invalid(Plan(mask.Replace("\"code\":", "\"path\":\"file\",\"code\":")));
        Invalid(Plan(mask.Replace("\"op\":", "\"op\":\"b\",\"op\":")));
        Invalid(Plan(Program(red, "0,1,0")));
        Invalid(Plan(Program(red.Replace("\"r\"", "\"unknown\""))));
        Invalid(Plan(Program(red.Replace("\"a\":0", "\"a\":3"))));
        Invalid(Plan(Program("""{"op":"+","a":0,"b":0}""")));
        Invalid(Plan(Program("""{"op":"percentile","a":101,"b":0}""")));
        Invalid(Plan(Program(red + """,{"op":"/","a":0,"b":0}""")));
        Invalid(Plan(Program("""{"op":"const","a":65535,"b":0},{"op":"*","a":0,"b":0}""")));
        Invalid(Plan(Program(string.Join(",", Enumerable.Repeat(red, 97)))));
        Invalid(Plan(string.Join(",", Enumerable.Repeat(mask, 4))));
        if (!OperatingSystem.IsWindows())
        {
            var gpu = Parse(Plan(Program(red, backend: "d3d11")));
            try { fx.Apply([b], gpu.Recognition, []); }
            catch (FxException) { return; }
            throw new Exception("GPU pass unexpectedly succeeded without D3D11");
        }
    }
}
