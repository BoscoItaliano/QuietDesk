//! The built-in illustration is never a remote frame. Decode it once on the
//! workspace's COM-initialized UI thread and retain only the BGRA pixels.

use std::sync::OnceLock;
use windows::Win32::Foundation::RECT;
use windows::Win32::Graphics::Gdi::*;
use windows::Win32::Graphics::Imaging::{
    CLSID_WICImagingFactory, GUID_WICPixelFormat32bppBGRA, IWICImagingFactory, WICBitmapDitherTypeNone, WICBitmapPaletteTypeCustom,
    WICDecodeMetadataCacheOnLoad,
};
use windows::Win32::System::Com::{CLSCTX_INPROC_SERVER, CoCreateInstance};

struct Image {
    width: i32,
    height: i32,
    data: Vec<u8>,
}

impl Image {
    fn load() -> windows::core::Result<Self> {
        let bytes = include_bytes!("../../../../../Resources/DeskCoast.jpg");
        unsafe {
            let factory: IWICImagingFactory = CoCreateInstance(&CLSID_WICImagingFactory, None, CLSCTX_INPROC_SERVER)?;
            let stream = factory.CreateStream()?;
            stream.InitializeFromMemory(bytes)?;
            let decoder = factory.CreateDecoderFromStream(&stream, std::ptr::null(), WICDecodeMetadataCacheOnLoad)?;
            let frame = decoder.GetFrame(0)?;
            let source = factory.CreateFormatConverter()?;
            source.Initialize(&frame, &GUID_WICPixelFormat32bppBGRA, WICBitmapDitherTypeNone, None, 0.0, WICBitmapPaletteTypeCustom)?;
            let (mut w, mut h) = (0, 0);
            source.GetSize(&mut w, &mut h)?;
            if w == 0 || h == 0 || w > 4096 || h > 2160 {
                return Err(windows::core::Error::from(windows::Win32::Foundation::E_INVALIDARG));
            }
            let mut data = vec![0; (4 * w * h) as usize];
            source.CopyPixels(std::ptr::null(), 4 * w, &mut data)?;
            Ok(Self { width: w as i32, height: h as i32, data })
        }
    }

    fn crop(&self, width: i32, height: i32) -> RECT {
        let w = (i64::from(self.height) * i64::from(width) / i64::from(height)).clamp(1, i64::from(self.width)) as i32;
        let h = (i64::from(self.width) * i64::from(height) / i64::from(width)).clamp(1, i64::from(self.height)) as i32;
        let left = (self.width - w) / 2;
        let top = (self.height - h) / 2;
        RECT { left, top, right: left + w, bottom: top + h }
    }
}

pub(super) fn paint(dc: HDC, bounds: &RECT, radius: i32) -> bool {
    static IMAGE: OnceLock<Option<Image>> = OnceLock::new();
    let (w, h) = (bounds.right - bounds.left, bounds.bottom - bounds.top);
    if w <= 0 || h <= 0 {
        return false;
    }
    let Some(image) = IMAGE.get_or_init(|| Image::load().ok()) else { return false };
    let source = image.crop(w, h);
    let info = BITMAPINFO {
        bmiHeader: BITMAPINFOHEADER {
            biSize: size_of::<BITMAPINFOHEADER>() as u32,
            biWidth: image.width,
            biHeight: -image.height,
            biPlanes: 1,
            biBitCount: 32,
            biCompression: BI_RGB.0,
            ..Default::default()
        },
        ..Default::default()
    };
    unsafe {
        let saved = SaveDC(dc);
        if saved == 0 {
            return false;
        }
        let clip = CreateRoundRectRgn(bounds.left, bounds.top, bounds.right + 1, bounds.bottom + 1, radius, radius);
        if !clip.is_invalid() {
            ExtSelectClipRgn(dc, Some(clip), RGN_AND);
            let _ = DeleteObject(clip.into());
        }
        SetStretchBltMode(dc, HALFTONE);
        let _ = SetBrushOrgEx(dc, 0, 0, None);
        let lines = StretchDIBits(
            dc,
            bounds.left,
            bounds.top,
            w,
            h,
            source.left,
            source.top,
            source.right - source.left,
            source.bottom - source.top,
            Some(image.data.as_ptr().cast()),
            &info,
            DIB_RGB_COLORS,
            SRCCOPY,
        );
        let _ = RestoreDC(dc, saved);
        lines > 0
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use windows::Win32::System::Ole::{OleInitialize, OleUninitialize};

    #[test]
    fn bundled_illustration_decodes_and_crops_around_the_center() {
        unsafe { OleInitialize(None) }.unwrap();
        let loaded = Image::load();
        unsafe { OleUninitialize() };
        let image = loaded.unwrap();
        assert_eq!(image.data.len(), (4 * image.width * image.height) as usize);
        for (width, height) in [(596, 162), (820, 328), (1040, 130), (1792, 832)] {
            let crop = image.crop(width, height);
            assert!((crop.left + crop.right - image.width).abs() <= 1);
            assert!((crop.top + crop.bottom - image.height).abs() <= 1);
            assert!(crop.left >= 0 && crop.top >= 0 && crop.right <= image.width && crop.bottom <= image.height);
            assert!(((crop.right - crop.left) * height - (crop.bottom - crop.top) * width).abs() <= width.max(height));
        }
    }
}
