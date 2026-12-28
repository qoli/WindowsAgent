using System.Runtime.InteropServices;
using System.Text;
using Vortice.D3DCompiler;
using Vortice.Direct3D;
using Vortice.Direct3D11;
using Vortice.DXGI;

namespace PpOcr.DirectML;

// Lazily owned by one worker. Only trusted template code and verified
// integer operands are compiled. No includes, user strings or paths.
internal sealed class D3D11Fx : IDisposable
{
    private readonly ID3D11Device device;
    private readonly ID3D11DeviceContext context;
    private const int HeaderWords = 3 + 101;

    public D3D11Fx()
    {
        using var factory = DXGI.CreateDXGIFactory1<IDXGIFactory1>();
        factory.EnumAdapters1(0, out var adapter).CheckError();
        using (adapter)
        {
            if ((adapter.Description1.Flags & AdapterFlags.Software) != 0)
                throw new ContractException("D3D11 FX requires hardware adapter 0");
            D3D11.D3D11CreateDevice(adapter, DriverType.Unknown, DeviceCreationFlags.None,
                [FeatureLevel.Level_11_0], out device, out context).CheckError();
        }
    }

    public IFxKernel Compile(FxPass pass)
    {
        var code = new StringBuilder("""
            Buffer<uint> src : register(t0);
            RWBuffer<uint> dst : register(u0);
            int sampleAt(int x, int y, int w, int h, int first, uint shift) {
                int at = first + clamp(y,0,h-1)*w + clamp(x,0,w-1);
                return int((src[at] >> shift) & 255u);
            }
            [numthreads(256,1,1)]
            void main(uint3 id: SV_DispatchThreadID) {
            """);
        code.AppendLine($"int header = int(id.y)*{HeaderWords};");
        code.AppendLine("""
            int first = int(src[header]), w = int(src[header+1]), h = int(src[header+2]);
            int pos = int(id.x);
            if (pos >= w*h) return;
            int x = pos % w, y = pos / w;
            """);
        for (int i = 0; i < pass.Code.Length; i++)
        {
            var (op, a, b) = pass.Code[i];
            var value = op switch
            {
                "const" => a.ToString(System.Globalization.CultureInfo.InvariantCulture),
                "percentile" => $"int(src[header+3+{a}])",
                "r" or "g" or "b" => $"sampleAt(x+({a}),y+({b}),w,h,first,{8 * "rgb".IndexOf(op[0])}u)",
                "+" or "-" or "*" => $"r{a} {op} r{b}",
                "/" => $"r{a} / r{b}",
                "min" or "max" => $"{op}(r{a},r{b})",
                _ => throw new ContractException("unsupported D3D11 FX instruction")
            };
            code.AppendLine($"int r{i} = {value};");
        }
        string Channel(int i) => $"(uint(clamp(r{pass.Output[i]},0,255)) << {8*i}u)";
        code.AppendLine($"dst[first+pos] = {Channel(0)} | {Channel(1)} | {Channel(2)}; }}");
        var binary = Compiler.Compile(code.ToString(), "main", "imagefx.hlsl", "cs_5_0", ShaderFlags.EnableStrictness);
        return new Kernel(this, device.CreateComputeShader(binary.Span), pass.Code.Any(op => op.Op == "percentile"));
    }

    private sealed class Kernel(D3D11Fx host, ID3D11ComputeShader shader, bool histogram) : IFxKernel
    {
        public void Execute(CapturedRegion[] batch, byte[][] outputs)
        {
            // Header per image: absolute pixel offset, width, height, quantiles.
            // Only pixels of the same image are visible to sampleAt.
            int offset = HeaderWords * batch.Length;
            int[] packed = new int[offset + batch.Sum(r => r.Width * r.Height)];
            for (int j = 0; j < batch.Length; j++)
            {
                var r = batch[j];
                int header = j * HeaderWords;
                packed[header] = offset;
                packed[header + 1] = r.Width;
                packed[header + 2] = r.Height;
                if (histogram) ImageFx.Percentiles(r.Rgb).CopyTo(packed, header + 3);
                var p = r.Rgb;
                for (int i = 0; i < p.Length; i += 3)
                    packed[offset++] = p[i] | (p[i+1] << 8) | (p[i+2] << 16);
            }
            host.Dispatch(shader, packed, batch.Max(r => r.Width * r.Height), batch.Length);
            offset = HeaderWords * batch.Length;
            foreach (var dst in outputs)
            {
                for (int i = 0; i < dst.Length; i += 3)
                {
                    int value = packed[offset++];
                    dst[i] = (byte)value;
                    dst[i+1] = (byte)(value >> 8);
                    dst[i+2] = (byte)(value >> 16);
                }
            }
        }
        public void Dispose() => shader.Dispose();
    }

    private void Dispatch(ID3D11ComputeShader shader, int[] packed, int maxPixels, int images)
    {
        uint count = (uint)packed.Length;
        using var input = device.CreateBuffer(packed, BindFlags.ShaderResource, ResourceUsage.Immutable);
        using var output = device.CreateBuffer(count * 4, BindFlags.UnorderedAccess);
        using var readback = device.CreateBuffer(count * 4, BindFlags.None, ResourceUsage.Staging, CpuAccessFlags.Read);
        using var view = device.CreateShaderResourceView(input, new ShaderResourceViewDescription(input, Format.R32_UInt, 0, count));
        using var target = device.CreateUnorderedAccessView(output, new UnorderedAccessViewDescription(output, Format.R32_UInt, 0, count));
        try
        {
            context.CSSetShaderResource(0, view);
            context.CSSetUnorderedAccessView(0, target);
            context.CSSetShader(shader);
            context.Dispatch((uint)((maxPixels + 255) / 256), (uint)images, 1);
            context.CopyResource(readback, output);
            var mapped = context.Map(readback, MapMode.Read);
            try
            {
                int start = HeaderWords * images;
                Marshal.Copy(mapped.DataPointer + start * sizeof(int), packed, start, packed.Length - start);
            }
            finally { context.Unmap(readback); }
        }
        finally { context.ClearState(); }
    }

    public void Dispose()
    {
        context.Dispose();
        device.Dispose();
    }
}
