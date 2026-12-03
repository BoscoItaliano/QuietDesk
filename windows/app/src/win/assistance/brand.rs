use quietdesk_core::assist_brand::MAX_ENVELOPE;
pub(super) use quietdesk_core::assist_brand::{Brand, EXPIRED, Profile, hidden_character};
use quietdesk_core::error::{DeskError, Result};
use std::fs::File;
use std::io::Read;

const TRUST: &[u8] = include_bytes!(concat!(env!("OUT_DIR"), "/assist-brand-trust.json"));
const PINNED: &[u8] = include_bytes!(concat!(env!("OUT_DIR"), "/assist-brand-pinned.json"));

pub(super) fn load() -> Result<Option<Brand>> {
    let path = std::env::current_exe()?.with_file_name("assist-brand.json");
    let file = match File::open(path) {
        Ok(file) => file,
        Err(error) if error.kind() == std::io::ErrorKind::NotFound && TRUST.is_empty() => return Ok(None),
        Err(error) if error.kind() == std::io::ErrorKind::NotFound => {
            return Err(DeskError::invalid("缺少协助品牌配置，请完整解压由服务方提供的协助包。"));
        }
        Err(_) => return Err(DeskError::invalid("无法读取协助品牌配置。")),
    };
    if TRUST.is_empty() {
        return Err(DeskError::invalid("此协助包没有内置品牌发行方，无法加载手动添加的品牌配置。"));
    }
    let mut envelope = Vec::new();
    file.take(MAX_ENVELOPE as u64 + 1).read_to_end(&mut envelope)?;
    let (brand, _) = Brand::verify(&envelope, TRUST)?;
    if envelope != PINNED {
        return Err(DeskError::invalid("协助品牌配置与此协助包不一致，请重新解压原始协助包。"));
    }
    Ok(Some(brand))
}
