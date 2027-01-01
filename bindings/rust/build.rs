use std::env;
use std::path::PathBuf;
use std::process::Command;

fn main() {
    println!("cargo:rerun-if-env-changed=BAUDTONE_LIB_DIR");
    let dir = match env::var_os("BAUDTONE_LIB_DIR") {
        Some(path) => {
            let dir = PathBuf::from(path)
                .canonicalize()
                .expect("native library directory");
            let archive = dir.join("libbaudtone.a");
            assert!(archive.is_file(), "missing {}", archive.display());
            println!("cargo:rerun-if-changed={}", archive.display());
            dir
        }
        None => build_archive(),
    };
    println!("cargo:rustc-link-search=native={}", dir.display());
    println!("cargo:rustc-link-lib=static=baudtone");
    match env::var("CARGO_CFG_TARGET_OS").unwrap().as_str() {
        "linux" => {
            for lib in ["pthread", "dl", "m"] {
                println!("cargo:rustc-link-lib={lib}");
            }
        }
        "macos" => {
            println!("cargo:rustc-link-lib=framework=CoreFoundation");
            println!("cargo:rustc-link-lib=framework=Security");
        }
        _ => {}
    }
}

fn build_archive() -> PathBuf {
    assert_eq!(
        env::var("HOST").unwrap(),
        env::var("TARGET").unwrap(),
        "cross builds require BAUDTONE_LIB_DIR with a target archive"
    );
    // Watch Go inputs, not the whole checkout: it contains Cargo's target directory.
    for path in [
        "go.mod",
        "go.sum",
        "config.go",
        "events.go",
        "framing.go",
        "modem.go",
        "pcm.go",
        "phase.go",
        "v8.go",
        "v8_menu.go",
        "v22bis.go",
        "v32.go",
        "bindings/c",
        "include/baudtone.h",
        "codec",
        "dsp",
        "dtmf",
        "fax",
        "internal",
        "modulation",
        "serial",
        "sip",
        "stream",
        "t38",
        "v42",
        "v42bis",
    ] {
        println!("cargo:rerun-if-changed=../../{path}");
    }
    let out = PathBuf::from(env::var_os("OUT_DIR").unwrap());
    let status = Command::new("go")
        .current_dir("../..")
        .env("CGO_ENABLED", "1")
        .args(["build", "-buildmode=c-archive", "-o"])
        .arg(out.join("libbaudtone.a"))
        .arg("./bindings/c")
        .status()
        .expect("install Go or set BAUDTONE_LIB_DIR");
    assert!(status.success(), "Go archive build failed: {status}");
    out
}
