namespace PpOcr.DirectML;

// One bounded image, one stage. No capture, model, file or resident service.
internal static class FxPreview
{
    internal static void Run(Stream input, Stream output)
    {
        using var document = TextRegionsWorkerProtocol.ReadFrame(input);
        var root = Contract.RequireObject(document.RootElement, "FX preview");
        var request = TextRegionsWorkerProtocol.ParseRequest(root, withFx: true);
        var plan = FxPlan.Parse(root.GetProperty("preprocessing"), regions: true);
        if (plan.Detection.Length > 0 && plan.Recognition.Length > 0)
            throw new ContractException("FX preview requires a single stage");
        using var fx = new ImageFx();
        var evidence = new FxEvidence(plan.HashKey);
        var result = plan.Detection.Length > 0
            ? fx.Apply([request.Region], plan.Detection, evidence.detection)
            : fx.Apply([request.Region], plan.Recognition, evidence.recognition);
        TextRegionsWorkerProtocol.WriteFrame(output, new
        {
            inputSha256 = request.Region.RgbSha256,
            rgbBase64 = result[0].Rgb,
            preprocessing = evidence,
        });
    }
}
