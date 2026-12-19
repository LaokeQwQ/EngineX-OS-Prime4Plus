#!/usr/bin/env python3
"""Generate the Qt 6 QShader (v9 .qsb) BT.709 YUV420P->RGB fragment shader for EngineX bootvid.

Pure Python standard library (struct + zlib), reproducible and self-contained.
Matches Qt 6.7.2 QRhiGles2's ShaderEffect QShaderDescription bit-for-bit:
  - Input:   qt_TexCoord0 (vec2, location 0)
  - Output:  fragColor (vec4, location 0)
  - Uniform: struct qt_buf { mat4 qt_Matrix; float qt_Opacity; } qt_ubuf (68 B, binding 0)
  - Sampler: sampler2D source (binding 1)

Decodes the packed single-channel GL_LUMINANCE texture (top 2/3 = Y, bottom-left 1/3 = U,
bottom-right 1/3 = V) uploaded by libengine-ui-hook.so from enginex-bootvid SHM, with
half-texel clamping inside each sub-rectangle to eliminate bilinear seam bleed at any scale.
"""
from __future__ import annotations

import pathlib
import struct
import sys
import zlib

# Core BT.709 limited-range YUV420P->RGB body shared across GLSL ES 1.00, GLSL 1.20, GLSL 1.50.
_YUV_MAIN_BODY = """    vec2 tc = clamp(qt_TexCoord0, vec2(0.0006, 0.0009), vec2(0.9994, 0.9991));
    vec2 yUv = vec2(tc.x, min(tc.y * 0.6666667, 0.6658));
    vec2 uUv = clamp(vec2(tc.x * 0.5, 0.6666667 + tc.y * 0.3333333), vec2(0.0011, 0.6675), vec2(0.4989, 0.9992));
    vec2 vUv = clamp(vec2(0.5 + tc.x * 0.5, 0.6666667 + tc.y * 0.3333333), vec2(0.5011, 0.6675), vec2(0.9989, 0.9992));
    {mp}float y = ({tex}(source, yUv).r - 0.0627451) * 1.1643836;
    {mp}float u = {tex}(source, uUv).r - 0.5019608;
    {mp}float v = {tex}(source, vUv).r - 0.5019608;
    {mp}vec3 rgb = clamp(vec3(
        y + 1.7927411 * v,
        y - 0.2132486 * u - 0.5329093 * v,
        y + 2.1124018 * u
    ), 0.0, 1.0);
    {out} = vec4(rgb, 1.0) * qt_ubuf.qt_Opacity;
"""

GLSL_ES_100 = (
    "#version 100\n"
    "precision highp float;\n"
    "precision highp int;\n\n"
    "struct qt_buf\n{\n    mat4 qt_Matrix;\n    float qt_Opacity;\n};\n\n"
    "uniform qt_buf qt_ubuf;\n"
    "uniform highp sampler2D source;\n"
    "varying vec2 qt_TexCoord0;\n\n"
    "void main()\n{\n"
    + _YUV_MAIN_BODY.format(tex="texture2D", out="gl_FragData[0]", mp="mediump ")
    + "}\n\n"
)

GLSL_120 = (
    "#version 120\n\n"
    "struct qt_buf\n{\n    mat4 qt_Matrix;\n    float qt_Opacity;\n};\n\n"
    "uniform qt_buf qt_ubuf;\n"
    "uniform sampler2D source;\n"
    "varying vec2 qt_TexCoord0;\n\n"
    "void main()\n{\n"
    + _YUV_MAIN_BODY.format(tex="texture2D", out="gl_FragData[0]", mp="")
    + "}\n\n"
)

GLSL_150 = (
    "#version 150\n\n"
    "struct qt_buf\n{\n    mat4 qt_Matrix;\n    float qt_Opacity;\n};\n\n"
    "uniform qt_buf qt_ubuf;\n"
    "uniform sampler2D source;\n"
    "out vec4 fragColor;\n"
    "in vec2 qt_TexCoord0;\n\n"
    "void main()\n{\n"
    + _YUV_MAIN_BODY.format(tex="texture", out="fragColor", mp="")
    + "}\n\n"
)


def _u32(v: int) -> bytes:
    return struct.pack(">I", v & 0xFFFFFFFF)


def _i32(v: int) -> bytes:
    return struct.pack(">i", v)


def _qstr(s: str) -> bytes:
    raw = s.encode("utf-16be")
    return _u32(len(raw)) + raw


def _qba(b: bytes) -> bytes:
    return _u32(len(b)) + b


def _inout_var(name: str, var_type: int, location: int, binding: int = -1, dset: int = -1) -> bytes:
    # QShaderDescription::InOutVariable (Qt 6.7 QShader v9 serialization).
    return (
        _qstr(name)
        + _u32(var_type)
        + _i32(location)
        + _i32(binding)
        + _i32(dset)
        + _u32(0)   # imageFormat
        + _u32(0)   # imageFlags
        + _u32(0)   # arrayDims.size()
        + b"\x00"   # perPatch (bool)
        + _u32(0)   # structMembers.size()
    )


def _block_member(name: str, var_type: int, offset: int, size: int, mat_stride: int = 0) -> bytes:
    # QShaderDescription::BlockVariable (Qt 6.7 QShader v9 serialization).
    return (
        _qstr(name)
        + _u32(var_type)
        + _i32(offset)
        + _i32(size)
        + _u32(0)  # arrayDims.size()
        + _i32(0)  # arrayStride
        + _i32(mat_stride)
        + b"\x00"  # matrixIsRowMajor (bool)
        + _u32(0)  # structMembers.size()
    )


def build_qsb_bytes() -> bytes:
    """Return compressed Qt 6 QShader v9 (.qsb) bytes for the YUV420P->RGB fragment shader."""
    buf = bytearray()
    buf += _u32(9)  # QShader v9
    buf += _u32(4)  # QShader::FragmentStage

    # QShaderDescription (395 bytes, bit-identical to Qt 6.7 shadereffect.frag.qsb).
    # 1. inVars: [qt_TexCoord0 (Vec2=2, loc=0)]
    buf += _u32(1)
    buf += _inout_var("qt_TexCoord0", 2, 0)
    # 2. outVars: [fragColor (Vec4=4, loc=0)]
    buf += _u32(1)
    buf += _inout_var("fragColor", 4, 0)
    # 3. uniformBlocks: [qt_buf / qt_ubuf, size=68, binding=0, dset=0]
    buf += _u32(1)
    buf += _qstr("qt_buf") + _qstr("qt_ubuf") + _i32(68) + _i32(0) + _i32(0)
    buf += _u32(2)
    buf += _block_member("qt_Matrix", 11, 0, 64, mat_stride=16)
    buf += _block_member("qt_Opacity", 1, 64, 4, mat_stride=0)
    # 4. pushConstantBlocks (0), storageBlocks (0)
    buf += _u32(0)
    buf += _u32(0)
    # 5. combinedImageSamplers: [source (Sampler2D=40, loc=-1, binding=1, dset=0)]
    buf += _u32(1)
    buf += _inout_var("source", 40, -1, binding=1, dset=0)
    # 6. separateImages, separateSamplers, storageImages, inBuiltins, outBuiltins,
    #    localSize[3], tessellation fields (all zero for standard fragment shader).
    buf += _u32(0) * 11
    assert len(buf) == 395, f"QShaderDescription size mismatch: {len(buf)} != 395"

    # Shader map: GLSL ES 1.00 (GLES2/3 Mali & Mesa), GLSL 1.20, GLSL 1.50.
    variants = [
        (1, 100, 1, 0, GLSL_ES_100.encode("utf-8"), b"main"),
        (1, 120, 0, 0, GLSL_120.encode("utf-8"), b"main"),
        (1, 150, 0, 0, GLSL_150.encode("utf-8"), b"main"),
    ]
    buf += _u32(len(variants))
    for src, ver, flags, variant, code, entry in variants:
        buf += _u32(src) + _u32(ver) + _u32(flags) + _u32(variant)
        buf += _qba(code) + _qba(entry)

    # Empty nativeResourceBindingMap (0) and separateToCombinedImageSamplerMappingList (0).
    buf += _u32(0)
    buf += _u32(0)

    uncompressed = bytes(buf)
    return _u32(len(uncompressed)) + zlib.compress(uncompressed, 9)


def main() -> int:
    default_out = pathlib.Path(__file__).resolve().parents[1] / "ui-mod/icons/splash/bootvid.frag.qsb"
    out = pathlib.Path(sys.argv[1]) if len(sys.argv) > 1 else default_out
    data = build_qsb_bytes()
    out.parent.mkdir(parents=True, exist_ok=True)
    out.write_bytes(data)
    print(f"Wrote {out} ({len(data)} bytes)")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
