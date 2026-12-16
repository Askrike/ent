fn main() {
    println!("cargo:rerun-if-changed=src");
    println!("cargo:rerun-if-changed=assets");
    println!("cargo:rerun-if-env-changed=ENT_BUILD");
    println!("cargo:rerun-if-env-changed=ENT_RELEASE_PUBLIC_KEY");
    println!("cargo:rerun-if-env-changed=ENT_DESKTOP_UPDATE_URL");
    let commit = std::env::var("ENT_BUILD").ok().filter(|c| !c.is_empty()).or_else(|| {
        std::process::Command::new("git")
            .args(["rev-parse", "--short=7", "HEAD"])
            .output()
            .ok()
            .filter(|out| out.status.success())
            .map(|out| String::from_utf8_lossy(&out.stdout).trim().to_string())
    });
    println!("cargo:rustc-env=ENT_BUILD_COMMIT={}", commit.unwrap_or_else(|| "dev".into()));
    let date = std::process::Command::new("date")
        .args(["-u", "+%Y-%m-%d %H:%M"])
        .output()
        .ok()
        .filter(|out| out.status.success())
        .map(|out| String::from_utf8_lossy(&out.stdout).trim().to_string())
        .unwrap_or_default();
    println!("cargo:rustc-env=ENT_BUILD_DATE={date}");
    println!("cargo:rerun-if-changed=assets/windows/ent.rc");
    println!("cargo:rerun-if-changed=assets/windows/ent.ico");
    if std::env::var("CARGO_CFG_TARGET_OS").is_ok_and(|os| os == "windows") {
        embed_resource::compile("assets/windows/ent.rc", embed_resource::NONE)
            .manifest_optional()
            .unwrap();
    }
}
