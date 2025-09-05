import { Component, inject, Input, OnInit } from "@angular/core";
import { Apollo } from "apollo-angular";
import { TranslocoService } from "@jsverse/transloco";
import { TimeAgoPipe } from "../pipes/time-ago.pipe";
import * as generated from "../graphql/generated";
import { ErrorsService } from "../errors/errors.service";
import { PaginatorComponent } from "../paginator/paginator.component";
import { FilesizePipe } from "../pipes/filesize.pipe";
import { AppModule } from "../app.module";
import {
  ITorrentFilesDatasource,
  TorrentFilesDatasource,
  TorrentFilesSingleDatasource,
} from "./torrent-files.datasource";
import {
  TorrentFilesController,
  TorrentFilesControls,
} from "./torrent-files.controller";

/**
 * 种子文件表格组件
 * 显示种子的文件列表，支持分页和文件信息展示
 */
@Component({
  selector: "app-torrent-files-table",  // 组件选择器
  standalone: true,                     // 独立组件
  imports: [AppModule, FilesizePipe, PaginatorComponent, TimeAgoPipe],  // 导入的模块和管道
  templateUrl: "./torrent-files-table.component.html",  // 模板文件路径
  styleUrl: "./torrent-files-table.component.scss",     // 样式文件路径
})
export class TorrentFilesTableComponent implements OnInit {
  private apollo = inject(Apollo);              // Apollo GraphQL客户端
  private errorsService = inject(ErrorsService);  // 错误处理服务
  protected transloco = inject(TranslocoService);  // 国际化服务

  @Input() torrent: generated.Torrent;  // 输入的种子数据

  protected controller: TorrentFilesController;    // 文件控制器
  protected dataSource: ITorrentFilesDatasource;   // 数据源

  protected displayedColumns = ["index", "path", "type", "size"];  // 显示的列

  protected controls: TorrentFilesControls;  // 控制参数

  /**
   * 组件初始化
   * 根据种子文件状态创建相应的数据源
   */
  ngOnInit() {
    this.controller = new TorrentFilesController(this.torrent.infoHash);  // 初始化控制器
    this.dataSource =
      this.torrent.filesStatus === "single"  // 判断是否为单文件种子
        ? new TorrentFilesSingleDatasource(this.torrent)  // 单文件数据源
        : new TorrentFilesDatasource(                     // 多文件数据源
            this.apollo,
            this.errorsService,
            this.controller.variables$,
          );
    this.controller.controls$.subscribe((ctrl) => {
      this.controls = ctrl;  // 订阅控制参数变化
    });
  }

  /**
   * 类型安全的表格项获取方法
   * 用于解决未类型化的表格单元格定义问题
   * @param item - 种子文件项
   * @returns 相同的种子文件项（用于类型推断）
   */
  item(item: generated.TorrentFile): generated.TorrentFile {
    return item;
  }
}
