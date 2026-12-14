use super::*;

impl Main {
    pub(super) fn refresh_account_lines(&mut self, state: &Snapshot, helper_error: Option<&str>) {
        if let Some(login) = self.account_ui.line_login.take() {
            match login.browser(state) {
                Browser::Waiting => self.account_ui.line_login = Some(login),
                Browser::Open { address, control_url } => {
                    if let Err(error) = crate::win::tailnet::open_auth(address, control_url) {
                        self.account_ui.message = error;
                    }
                }
                Browser::Done => {}
            }
        }
        if self.workspace.page() != Page::AccountLines {
            return;
        }
        let (mode_options, mode_selected, mode_editable) = account_lines::public_mode_options(state);
        if self.account_ui.public_mode_options != mode_options {
            self.message(LINE_PUBLIC_MODE, CB_RESETCONTENT, 0, 0);
            for opt in &mode_options {
                self.message(LINE_PUBLIC_MODE, CB_ADDSTRING, 0, wide(&opt.label).as_ptr() as isize);
            }
            self.account_ui.public_mode_options = mode_options;
        }
        if !self.account_ui.public_mode_options.is_empty() && self.message(LINE_PUBLIC_MODE, CB_GETCURSEL, 0, 0) != mode_selected as isize {
            self.message(LINE_PUBLIC_MODE, CB_SETCURSEL, mode_selected, 0);
        }
        let page_count = state.lines.len().div_ceil(LINE_ROWS).max(1);
        if self.account_ui.line_page >= page_count {
            self.account_ui.line_page = page_count - 1;
        }
        let start = self.account_ui.line_page * LINE_ROWS;
        let visible_lines = state.lines.get(start..).unwrap_or(&[]);
        let manual = self.settings.headscale_enabled.then(|| crate::win::tailnet::normalized_control_url(&self.settings.headscale_control_url).ok()).flatten();
        let mut visibility = [Visibility::default(); LINE_ROWS];
        self.account_ui.line_rows.clear();
        for (row, (line, visibility)) in visible_lines.iter().zip(&mut visibility).enumerate() {
            self.account_ui.line_rows.push(line.id.clone());
            *visibility = account_lines::visibility(line, state);
            let id = |field| account_lines::control(row, field);
            self.set_text(id(Field::Name), &account_lines::title(line));
            self.set_text(id(Field::Status), &account_lines::status(line));
            self.set_text(id(Field::Detail), &account_lines::detail(line, state, manual.as_deref()));
            self.message(id(Field::Toggle), BM_SETCHECK, usize::from(line.enabled), 0);
            let available = !self.account_ui.dirty;
            let waiting = self.account_ui.line_login.as_ref().is_some_and(|pending| pending.line == line.id);
            unsafe {
                let _ = EnableWindow(self.item(id(Field::Toggle)), available);
                let _ = EnableWindow(self.item(id(Field::Login)), available && !waiting);
                let _ = EnableWindow(self.item(id(Field::Dismiss)), available);
            }
        }
        let paging = state.lines.len() > LINE_ROWS;
        self.workspace.show_account_lines(visibility);
        self.workspace.show_account_lines_controls(!self.account_ui.public_mode_options.is_empty(), paging);
        unsafe {
            let _ = EnableWindow(self.item(LINE_WEB), !self.account_ui.dirty);
            let _ = EnableWindow(self.item(LINE_PUBLIC_MODE), !self.account_ui.dirty && mode_editable);
            let _ = EnableWindow(self.item(LINE_PREV), self.account_ui.line_page > 0);
            let _ = EnableWindow(self.item(LINE_NEXT), self.account_ui.line_page + 1 < page_count);
        }
        let paging_status =
            if paging { format!("第 {}/{page_count} 页 · 共 {} 条线路", self.account_ui.line_page + 1, state.lines.len()) } else { String::new() };
        let message = helper_error.unwrap_or_else(|| {
            if !self.account_ui.message.is_empty() {
                &self.account_ui.message
            } else if state.lines.is_empty() {
                "暂无账号线路"
            } else {
                &paging_status
            }
        });
        self.set_text(LINE_PAGE_STATUS, message);
    }

    pub(super) fn line_command(&mut self, id: usize) {
        if self.workspace.page() != Page::AccountLines {
            return;
        }
        if id == LINE_PREV {
            if self.account_ui.line_page > 0 {
                self.account_ui.line_page -= 1;
                self.refresh_account();
            }
            return;
        }
        if id == LINE_NEXT {
            self.account_ui.line_page += 1;
            self.refresh_account();
            return;
        }
        if self.account_ui.dirty {
            return;
        }
        let Some(account) = self.account.get() else { return };
        let Some(state) = account.snapshot() else { return };
        let Some(owner) = state.membership() else { return };
        let (operation, params, action) = if id == LINE_WEB {
            ("account.webLink", json!({}), Action::LineWeb(owner))
        } else if id == LINE_PUBLIC_MODE {
            let index = self.message(LINE_PUBLIC_MODE, CB_GETCURSEL, 0, 0);
            let Ok(index) = usize::try_from(index) else { return };
            let Some(choice) = self.account_ui.public_mode_options.get(index) else { return };
            ("account.publicNetwork.set", json!({"mode": choice.mode, "fixedNodeID": choice.fixed_node_id}), Action::Update)
        } else {
            let Some((row, field)) = account_lines::command(id) else { return };
            let Some(line_id) = self.account_ui.line_rows.get(row) else { return };
            let Some(line) = state.lines.iter().find(|line| &line.id == line_id) else { return };
            match field {
                Field::Toggle => ("account.line.setEnabled", json!({"line":line.id,"enabled":self.message(id, BM_GETCHECK, 0, 0) == 1}), Action::Update),
                Field::Copy => {
                    if !line.ip.is_empty()
                        && let Err(error) = clipboard::set_text(&line.ip)
                    {
                        self.alert(&error.to_string());
                    }
                    return;
                }
                Field::Login if account_lines::eligible_for_browser(line) => {
                    ("account.line.login", json!({"line":line.id}), Action::LineLogin(account_lines::Login::new(owner, line)))
                }
                Field::Dismiss => {
                    let Some(notice) = account_lines::notice(line, &state) else { return };
                    ("account.notices.dismiss", json!({"id":notice.id}), Action::Update)
                }
                _ => return,
            }
        };
        self.account_ui.begin(account, operation, params, action);
        self.refresh_account();
    }
}
