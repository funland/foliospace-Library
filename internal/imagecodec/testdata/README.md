# Synthetic JPEG fixture

`asymmetric-progressive.jpeg` is a generated 19×21 progressive JFIF image
with distinct chroma patterns and sampling factors Y 2×2, Cb 1×1, Cr 1×2.
It contains one interleaved DC scan and one AC scan per component. Its pixels
verify independent horizontal and vertical chroma expansion at block boundaries
and at the cropped bottom-right edge. The same file is stored in the archive
fixture `Synthetic progressive JPEG chapter.cbr`.
