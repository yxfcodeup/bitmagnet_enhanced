import { Component, Input } from "@angular/core";
import * as generated from "../graphql/generated";
import { AppModule } from "../app.module";

/**
 * 种子标签组件
 * 用于显示种子的标签信息，如内容类型、文件类型等
 */
@Component({
  selector: "app-torrent-chips",  // 组件选择器
  standalone: true,               // 独立组件
  imports: [AppModule],           // 导入的模块
  templateUrl: "./torrent-chips.component.html",  // 模板文件路径
  styleUrl: "./torrent-chips.component.scss",     // 样式文件路径
})
export class TorrentChipsComponent {
  /**
   * 种子内容输入属性
   * 接收要显示的种子内容数据
   */
  @Input() torrentContent: generated.TorrentContent;
}
