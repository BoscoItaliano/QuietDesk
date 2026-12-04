window.MAC_GUEST = {
 invite:['开始临时协助','GuestApp','填写账号服务器，生成协助码或领取技术员提供的邀请。品牌版本可预设服务及观看范围。'],
 waiting:['等待技术员','GuestSession','通过可信渠道交付本次协助码。技术员领取后求助者仍须亲自确认，过期和撤销均结束邀请。'],
 consent:['核对技术员与共享范围','GuestApp','审查服务提供者、技术员、屏幕录制权限。可拒绝、同意观看主屏幕或只选一个窗口。'],
 window:['选择一个窗口','SelectedWindowPicker','macOS 14.2 起使用单窗口系统选择器；选定范围在当前会话固定。取消或失去窗口时结束。'],
 application:['登记本机 App','ApprovedApplication','macOS 15.2 起可登记本机应用，本次启动后再次核对应用身份并由本人选窗。登记保留到协助程序退出。'],
 desktop:['主屏幕共享','GuestApp','求助者可随时结束。主屏幕的键鼠控制需辅助功能生效并单独授予；仅观看品牌配置隐藏控制入口。'],
 single:['单窗口观看','GuestApp','仅发送选中的窗口，准许的输入范围为零。窗口关闭或登记的应用退出即结束协助。'],
 ended:['协助已结束','GuestSession','拒绝、撤回、取消选择、过期或主动结束后停止共享。'],
 sdk:['宿主嵌入入口','../QuietDeskAssistSDK/AssistanceHost','外部应用可显示同一个本地面板、查询状态或结束。现场同意保留在协助面板。']
};
window.DESIGN_MAP=(window.DESIGN_MAP||[]).concat(Object.entries(window.MAC_GUEST).map(([view,[title,file,detail]])=>({platform:'mac-assist',view,title,source:file.startsWith('../')?'Sources/QuietDeskAssistSDK/AssistanceHost.swift':'Sources/QuietDeskAssist/'+file+'.swift',detail})));
