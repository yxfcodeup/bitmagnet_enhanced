import { Component } from "@angular/core";
import { RouterOutlet } from "@angular/router";

/**
 * 主页面组件，用于显示所有种子内容的入口。
 * 该组件作为路由的根组件，负责加载和渲染种子列表页面。
 * 通过 @Component 装饰器定义组件元信息，包括模板路径和样式路径。
 */
@Component({
  selector: "app-torrents",
  standalone: true,
  imports: [RouterOutlet],
  templateUrl: "./torrents.component.html",
  styleUrl: "./torrents.component.scss",
})
export class TorrentsComponent {}
