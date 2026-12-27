import CoreGraphics
import Vision

/// What a picture looks like, as numbers. Two pictures that look alike have numbers close together.
public protocol PicturePrinting: Sendable {
    /// Blocks until the numbers are made. It is called on a thread of its own.
    func vector(of image: CGImage) throws -> [Float]
}

/// The feature print of macOS. The revision is fixed, so that a new macOS does not change what counts as
/// similar. Revision 2 is in every macOS from 14 on.
public struct VisionPicturePrint: PicturePrinting {
    public static let revision = VNGenerateImageFeaturePrintRequestRevision2

    /// The whole picture is fitted into the square the request wants, its shape kept: a crop would hide the
    /// edges, where two pictures can differ.
    static let cropAndScale = VNImageCropAndScaleOption.scaleFit

    public init() {}

    public func vector(of image: CGImage) throws -> [Float] {
        let observation = try observation(of: image)
        guard observation.elementType == .float, observation.elementCount > 0,
              observation.data.count == observation.elementCount * MemoryLayout<Float>.size else {
            throw PictureFailure.noPrint
        }
        return observation.data.withUnsafeBytes { Array($0.bindMemory(to: Float.self)) }
    }

    func observation(of image: CGImage) throws -> VNFeaturePrintObservation {
        let request = VNGenerateImageFeaturePrintRequest()
        request.revision = Self.revision
        request.imageCropAndScaleOption = Self.cropAndScale
        try VNImageRequestHandler(cgImage: image, options: [:]).perform([request])
        guard let observation = request.results?.first as? VNFeaturePrintObservation else { throw PictureFailure.noPrint }
        return observation
    }
}
