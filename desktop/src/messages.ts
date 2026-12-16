/** Shell strings only; the web client provides its own localized product copy. */
export interface DesktopMessages {
  fileMenu: string;
  viewMenu: string;
  helpMenu: string;
  checkUpdates: string;
  settings: string;
  changeServer: string;
  liveStage: string;
  loadFailedTitle: string;
  loadFailedBody: string;
  retry: string;
  quit: string;
  showWindow: string;
  quitApp: string;
  testNotificationTitle: string;
  testNotificationBody: string;
}

const ZH: DesktopMessages = {
  fileMenu: "文件",
  viewMenu: "视图",
  helpMenu: "帮助",
  checkUpdates: "检查更新…",
  settings: "设置…",
  changeServer: "切换实例…",
  liveStage: "运行视窗",
  loadFailedTitle: "无法打开实例",
  loadFailedBody: "请检查网络连接和实例地址后重试。",
  retry: "重试",
  quit: "退出",
  showWindow: "显示 PodGents",
  quitApp: "退出 PodGents",
  testNotificationTitle: "PodGents 系统通知已启用",
  testNotificationBody: "智能体完成运行或请求审批时会在这里提醒你。",
};

const EN: DesktopMessages = {
  fileMenu: "File",
  viewMenu: "View",
  helpMenu: "Help",
  checkUpdates: "Check for Updates…",
  settings: "Settings…",
  changeServer: "Change Instance…",
  liveStage: "Live Stage",
  loadFailedTitle: "Cannot open the instance",
  loadFailedBody: "Check the network connection and instance address, then try again.",
  retry: "Retry",
  quit: "Quit",
  showWindow: "Show PodGents",
  quitApp: "Quit PodGents",
  testNotificationTitle: "PodGents notifications ready",
  testNotificationBody: "You will see alerts here when runs finish or need approval.",
};

export function messagesForLocale(locale: string): DesktopMessages {
  return locale.toLowerCase().startsWith("zh") ? ZH : EN;
}
