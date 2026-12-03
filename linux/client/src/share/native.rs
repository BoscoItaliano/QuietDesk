use std::{ffi::c_void, os::raw::c_char};

unsafe extern "C" {
    pub fn qd_login_open() -> *mut c_void;
    pub fn qd_login_free(login: *mut c_void);
    pub fn qd_login_status(login: *mut c_void) -> i32;
    pub fn qd_panel_open() -> *mut c_void;
    pub fn qd_panel_free(panel: *mut c_void);
    pub fn qd_panel_poll(panel: *mut c_void) -> i32;
    pub fn qd_panel_state(panel: *mut c_void, state: i32, details: *const c_char, control: i32);
    pub fn qd_screen_open() -> *mut c_void;
    pub fn qd_screen_free(screen: *mut c_void);
    pub fn qd_screen_size(screen: *mut c_void) -> u32;
    pub fn qd_screen_control(screen: *mut c_void) -> i32;
    pub fn qd_screen_input(screen: *mut c_void, kind: u8, detail: u8, x: i16, y: i16) -> i32;
    pub fn qd_encoder_open(size: u32, width: i32, height: i32, fps: i32, mbps: i32) -> *mut c_void;
    pub fn qd_encoder_free(encoder: *mut c_void);
    pub fn qd_encoder_frame(encoder: *mut c_void, key: i32, bytes: *mut *const u8) -> i32;
}
