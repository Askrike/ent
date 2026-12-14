fn main() {
    println!("cargo:rerun-if-changed=assets/windows/ent.rc");
    println!("cargo:rerun-if-changed=assets/windows/ent.ico");
    if std::env::var("CARGO_CFG_TARGET_OS").is_ok_and(|os| os == "windows") {
        embed_resource::compile("assets/windows/ent.rc", embed_resource::NONE)
            .manifest_optional()
            .unwrap();
    }
}
