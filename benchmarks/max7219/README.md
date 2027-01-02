# MAX7219 display firmware build test

[upstream/](upstream/) contains the three C files, application header and
[MIT license](upstream/LICENSE) from Vishal Shrivastava's
[MAX7219_EFM8BB3 at fc534ac6b2a17dd2e0ac8eda1e3053258be6fb80](https://github.com/VishalCSIO/MAX7219_EFM8BB3/tree/fc534ac6b2a17dd2e0ac8eda1e3053258be6fb80).
Copyright (c) 2024 Vishal Shrivastava. Keep the copyright and license
notice with copies or substantial portions of this firmware.

The files are byte-for-byte copies, including the Hardware Configurator
comments and the spelling of `MAX7291-EFM8_main.c`. The upstream README
and its linked photograph are omitted. Keep local adaptations in
[compat/](compat/) and verify the source and license against the pinned
revision when updating the fixture.

The two compatibility headers are part of djnz51 under the
[project license](../../LICENSE). They use djnz51's own device definitions
and supply an empty `enter_DefaultMode_from_RESET` because the upstream
repository omits the board initialization code. No vendor SDK is required.

Run the build regression from the repository root with

```sh
go test -count=1 -run '^TestMAX7219Build$' ./internal/mcs51
```

The test compiles and links all three translation units for the EFM8BB31F64G.
It checks the reset vector and main function. The image lacks board setup
and is unsuitable for flashing. The test does not exercise the display.
