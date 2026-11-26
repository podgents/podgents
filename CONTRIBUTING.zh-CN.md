# 为 PodGents 贡献

**简体中文** · [English](CONTRIBUTING.md)

感谢参与 PodGents！提交 Pull Request 前，请先阅读下面的许可、CLA 与提交签名要求。

## 1. 许可与贡献者许可协议（CLA）

PodGents 使用 **Apache License 2.0 及 PodGents 附加条款**（[LICENSE](LICENSE)）。

每位贡献者必须先签署 [PodGents CLA](CLA.md)，Pull Request 才能合入：

1. 向 `main` 提交 Pull Request。
2. CLA Assistant 工作流会评论提示你阅读 [CLA.md](CLA.md)。
3. 在 Pull Request 中回复：

```text
I have read the CLA Document and I hereby sign the CLA
```

签名会自动记录到 `.github/cla/signatures.json`。

## 2. 提交签名（GPG）

为核验作者身份并保护供应链完整，建议贡献者使用已在 GitHub 登记的 GPG 密钥签署 Git 提交：

```bash
# 1. 如无密钥，先生成（Ed25519 / RSA 4096）
gpg --full-generate-key

# 2. 列出私钥并复制 key ID
gpg --list-secret-keys --keyid-format=long

# 3. 配置 Git 用该密钥签署提交（user.email 必须已在 GitHub 验证）
git config --global user.signingkey <KEY_ID>
git config --global commit.gpgsign true
git config --global tag.gpgSign true
# Apple Silicon macOS 使用 Homebrew 时显式指定 gpg：
git config --global gpg.program /opt/homebrew/bin/gpg

# 4. 导出公钥并添加到 GitHub（Settings -> SSH and GPG keys，或用 gh CLI）
gpg --armor --export <KEY_ID> | gh gpg-key add -
```

用 `git log --show-signature -n 1` 本地校验。

## 3. 开发与 Pull Request

- 工程架构、模块边界、状态机与测试命令见 [docs/ARCHITECTURE.zh-CN.md](docs/ARCHITECTURE.zh-CN.md)。
- Pull Request 保持聚焦；提交信息用英文，不写任务编号；推送前运行相关的 `contracts`、`server`、
  `daemon`、`cli`、`web` 或 `desktop` 测试。
- CI 只在 Pull Request 上运行，覆盖版本一致性、Go 格式与 vet、web 与 desktop 类型检查等快速静态检查，不跑测试套件，所以请保证本地测试通过。
