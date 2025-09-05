import { Component, EventEmitter, inject, Input, Output } from "@angular/core";
import { Apollo } from "apollo-angular";
import { map } from "rxjs/operators";
import * as generated from "../graphql/generated";
import { AppModule } from "../app.module";
import { ErrorsService } from "../errors/errors.service";

/**
 * 种子重新处理组件
 * 提供重新处理种子的功能，包括分类器重新匹配、API禁用等选项
 */
@Component({
  selector: "app-torrent-reprocess",  // 组件选择器
  standalone: true,                   // 独立组件
  imports: [AppModule],               // 导入的模块
  templateUrl: "./torrent-reprocess.component.html",  // 模板文件路径
  styleUrl: "./torrent-reprocess.component.scss",     // 样式文件路径
})
export class TorrentReprocessComponent {
  @Input() infoHashes: string[];  // 输入的种子信息哈希数组
  apollo = inject(Apollo);        // Apollo GraphQL客户端
  errors = inject(ErrorsService); // 错误处理服务

  classifierRematch = false;      // 分类器重新匹配选项
  apisDisabled = true;            // 禁用API选项
  localSearchDisabled = true;     // 禁用本地搜索选项

  @Output() updated = new EventEmitter<null>();  // 更新完成事件发射器

  /**
   * 重新处理种子
   * 调用GraphQL API重新处理指定的种子
   */
  reprocess() {
    this.apollo
      .mutate<
        generated.TorrentReprocessMutation,
        generated.TorrentReprocessMutationVariables
      >({
        mutation: generated.TorrentReprocessDocument,  // GraphQL变更文档
        variables: {
          input: {
            infoHashes: this.infoHashes,           // 要重新处理的种子哈希
            classifierRematch: this.classifierRematch,  // 分类器重新匹配
            apisDisabled: this.apisDisabled,       // 是否禁用API
            localSearchDisabled: this.localSearchDisabled,  // 是否禁用本地搜索
          },
        },
      })
      .pipe(
        map(() => {
          this.updated.emit(null);  // 发射更新完成事件
        }),
      )
      .subscribe();
  }
}
