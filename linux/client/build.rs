fn main() {
    #[cfg(feature = "desktop")]
    {
        println!("cargo:rerun-if-changed=src/native");
        let mut build = cc::Build::new();
        for package in ["sdl2", "libavcodec", "libavutil", "libswscale"] {
            let mut config = pkg_config::Config::new();
            if package == "sdl2" {
                config.atleast_version("2.26");
            }
            let library = config
                .probe(package)
                .unwrap_or_else(|error| panic!("Desktop dependency {package}: {error}"));
            build.includes(library.include_paths);
        }
        build
            .files(["src/native/window.c", "src/native/decoder.c"])
            .compile("quietdesk_desktop");
    }
}
