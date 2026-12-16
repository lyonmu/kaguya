import AppKit
import QuartzCore

// 从同一张原图直接绘制各倍率，避免小图反复缩放导致线条模糊。
guard CommandLine.arguments.count == 3,
      let source = NSImage(contentsOfFile: CommandLine.arguments[1]),
      let image = source.cgImage(forProposedRect: nil, context: nil, hints: nil)
else {
    throw CocoaError(.fileReadCorruptFile)
}
let output = URL(fileURLWithPath: CommandLine.arguments[2], isDirectory: true)

func icon(pixels: Int) throws -> Data {
    guard let bitmap = NSBitmapImageRep(
        bitmapDataPlanes: nil, pixelsWide: pixels, pixelsHigh: pixels,
        bitsPerSample: 8, samplesPerPixel: 4, hasAlpha: true, isPlanar: false,
        colorSpaceName: .deviceRGB, bytesPerRow: 0, bitsPerPixel: 0
    ), let context = NSGraphicsContext(bitmapImageRep: bitmap)?.cgContext else {
        throw CocoaError(.fileWriteUnknown)
    }

    // 1024 px 画布上图标占 824 px。统一连续圆角和不透明底色，
    // 避免 macOS 把带半透明边缘的原图再嵌入一层灰色底板。
    let side = CGFloat(pixels)
    let margin = (side * 100 / 1024).rounded()
    let tile = CALayer()
    tile.bounds = CGRect(x: 0, y: 0, width: side - 2 * margin, height: side - 2 * margin)
    tile.cornerCurve = .continuous
    tile.cornerRadius = tile.bounds.width * 0.225
    tile.masksToBounds = true
    tile.backgroundColor = CGColor(red: 0.987, green: 0.978, blue: 0.97, alpha: 1)

    let portrait = CALayer()
    let bleed = tile.bounds.width * 0.01
    portrait.frame = tile.bounds.insetBy(dx: -bleed, dy: -bleed)
    portrait.contents = image
    tile.addSublayer(portrait)
    context.interpolationQuality = .high
    context.translateBy(x: margin, y: margin)
    tile.render(in: context)
    guard let png = bitmap.representation(using: .png, properties: [:]) else {
        throw CocoaError(.fileWriteUnknown)
    }
    return png
}

for size in [16, 32, 128, 256, 512] {
    for scale in [1, 2] {
        let suffix = scale == 2 ? "@2x" : ""
        let name = "icon_\(size)x\(size)\(suffix).png"
        try icon(pixels: size * scale).write(to: output.appendingPathComponent(name))
    }
}
