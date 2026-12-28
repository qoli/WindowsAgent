using System.Linq.Expressions;

namespace PpOcr.DirectML;

// Compile the verified arithmetic into a straight-line pixel delegate once.
// CPU here is explicitly selected image preparation, never an ONNX provider.
internal sealed class CpuFx : IFxKernel
{
    private delegate int Pixel(byte[] rgb, int offset, int width, int[] percentiles);
    private readonly Pixel pixel;
    private readonly bool histogram;

    public CpuFx(FxPass pass)
    {
        histogram = pass.Code.Any(op => op.Op == "percentile");
        var rgb = Expression.Parameter(typeof(byte[]));
        var offset = Expression.Parameter(typeof(int));
        var width = Expression.Parameter(typeof(int));
        var percentiles = Expression.Parameter(typeof(int[]));
        var regs = pass.Code.Select(_ => Expression.Variable(typeof(int))).ToArray();
        var expressions = new List<Expression>();
        static ConstantExpression Int(int n) => Expression.Constant(n);
        static Expression MathCall(string name, Expression a, Expression b) =>
            Expression.Call(typeof(Math), name, null, a, b);
        for (int i = 0; i < regs.Length; i++)
        {
            var (op, a, b) = pass.Code[i];
            Expression value = op switch
            {
                "const" => Int(a),
                "percentile" => Expression.ArrayIndex(percentiles, Int(a)),
                "r" or "g" or "b" => Expression.Convert(Expression.ArrayIndex(rgb,
                    Expression.Add(a == 0 && b == 0 ? offset : Expression.Call(typeof(CpuFx), nameof(Neighbor),
                        null, offset, width, Expression.ArrayLength(rgb), Int(a), Int(b)),
                        Int("rgb".IndexOf(op[0])))), typeof(int)),
                "+" => Expression.Add(regs[a], regs[b]),
                "-" => Expression.Subtract(regs[a], regs[b]),
                "*" => Expression.Multiply(regs[a], regs[b]),
                "/" => Expression.Divide(regs[a], regs[b]),
                "min" => MathCall(nameof(Math.Min), regs[a], regs[b]),
                "max" => MathCall(nameof(Math.Max), regs[a], regs[b]),
                _ => throw new ContractException("unsupported CPU FX instruction")
            };
            expressions.Add(Expression.Assign(regs[i], value));
        }
        Expression Channel(int index) => Expression.LeftShift(
            Expression.Call(typeof(Math), nameof(Math.Clamp), null, regs[pass.Output[index]], Int(0), Int(255)),
            Int(index * 8));
        expressions.Add(Expression.Or(Channel(0), Expression.Or(Channel(1), Channel(2))));
        pixel = Expression.Lambda<Pixel>(Expression.Block(regs, expressions), rgb, offset, width, percentiles).Compile();
    }

    private static int Neighbor(int offset, int width, int length, int dx, int dy)
    {
        int i = offset / 3;
        int x = Math.Clamp(i % width + dx, 0, width - 1);
        int y = Math.Clamp(i / width + dy, 0, length / 3 / width - 1);
        return (y * width + x) * 3;
    }

    public void Execute(CapturedRegion[] batch, byte[][] outputs)
    {
        for (int j = 0; j < batch.Length; j++)
        {
            var source = batch[j];
            var q = histogram ? ImageFx.Percentiles(source.Rgb) : Array.Empty<int>();
            var dst = outputs[j];
            for (int i = 0; i < dst.Length; i += 3)
            {
                int value = pixel(source.Rgb, i, source.Width, q);
                dst[i] = (byte)value;
                dst[i + 1] = (byte)(value >> 8);
                dst[i + 2] = (byte)(value >> 16);
            }
        }
    }

    public void Dispose() { }
}
