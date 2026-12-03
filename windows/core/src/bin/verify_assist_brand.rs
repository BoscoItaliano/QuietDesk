use quietdesk_core::assist_brand::{Brand, MAX_ANCHOR, MAX_ENVELOPE};
use std::{env, error::Error, fs, io::Read, path::Path};

fn bounded(path: &Path, limit: usize) -> std::io::Result<Vec<u8>> {
    let mut data = Vec::new();
    fs::File::open(path)?.take(limit as u64 + 1).read_to_end(&mut data)?;
    Ok(data)
}

fn main() -> Result<(), Box<dyn Error>> {
    let args: Vec<_> = env::args_os().skip(1).collect();
    let [manifest, trust, stage] = args.as_slice() else {
        return Err("usage: verify-assist-brand SIGNED-MANIFEST PUBLIC-TRUST STAGING-DIRECTORY".into());
    };
    let envelope = bounded(Path::new(manifest), MAX_ENVELOPE)?;
    let anchor = bounded(Path::new(trust), MAX_ANCHOR)?;
    let (_, public) = Brand::verify(&envelope, &anchor)?;
    let stage = Path::new(stage);
    fs::write(stage.join("assist-brand-trust.json"), serde_json::to_vec(&public)?)?;
    fs::write(stage.join("assist-brand.json"), envelope)?;
    Ok(())
}
