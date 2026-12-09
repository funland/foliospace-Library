# JPEG chroma sampling compatibility

The decoder sources are from Go 1.24.7's `image/jpeg` package under the BSD
license in this directory. FolioSpace uses them only as a fallback for unequal
Cb/Cr sampling rejected by the standard decoder. This backports the component
expansion approach in [Go change 30d8734](https://go.googlesource.com/go/+/30d873462fd42c7fc940fe96ca68dfe396f350c7)
for files whose luma component has the largest sampling factors. The encoded
JPEG stays intact.

This package is called explicitly and does not register an image decoder.
Compatibility decodes are serialized by the caller and limited here to
12 megapixels and 64 scans. Once the build baseline includes the upstream fix,
remove this package and use the standard decoder for these JPEGs.
