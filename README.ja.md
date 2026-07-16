# bivouac

[English](README.md) | 日本語

`bivouac` は [AWS Lambda MicroVMs](https://aws.amazon.com/lambda/lambda-microvms/)
上に一時的な開発・実行環境を作成し、管理するためのCLIです。Dockerに近い操作感で、
イメージのビルド、Firecracker microVMの起動、シェル接続、ファイル転送を行えます。

参照イメージに含めるのはOS、[aqua](https://aquaproj.github.io/)、
[mise](https://mise.jdx.dev/)、[rclone](https://rclone.org/)だけです。
`bivouac run` はMicroVM起動後に、現在のプロジェクトの `aqua.yaml` やmise設定を
アップロードして必要なツールをインストールします。そのため、ベース環境を変更しない限り、
ツールのバージョン変更だけでイメージを再ビルドする必要はありません。

> [!NOTE]
> AWS Lambda MicroVMsは2026年6月に提供開始されたサービスです。本番ワークフローへ
> 組み込む前に、AWSの提供状況、料金、クォータ、対応リージョンを確認してください。

## 主な機能

- DockerfileからLambda MicroVMイメージをビルドまたは更新
- 一時的なMicroVMをフォアグラウンドまたはバックグラウンドで起動
- AWS管理の `SHELL_INGRESS` を使ったPTYシェル接続
- 起動後のaqua・miseツールのプロビジョニング
- `bivouac cp` によるMicroVMとの単一ファイル転送
- MicroVMおよびイメージの一覧表示と削除
- Jsonnet、環境変数、Terraform stateを利用した設定

`build`、`run`、`attach`、`cp`、`ls`、`rm`、`rmi` が実装済みです。
現在の `cp` は通常ファイル1個の転送に対応しており、ディレクトリ転送には未対応です。

## クイックスタート

### 1. bivouacをインストール

[GitHub Releases](https://github.com/mackee/bivouac/releases/latest) から
OSとCPUに合ったアーカイブをダウンロードして展開し、`bivouac`
（Windowsでは `bivouac.exe`）を `PATH` の通った場所に配置します。

| OS | アーキテクチャ | 形式 |
| --- | --- | --- |
| macOS | amd64、arm64 | `tar.gz` |
| Linux | amd64、arm64 | `tar.gz` |
| Windows | amd64、arm64 | `zip` |

インストールを確認します。

```console
$ bivouac --version
```

Go 1.26.1以降を使ってソースからビルドすることもできます。

```sh
git clone https://github.com/mackee/bivouac.git
cd bivouac
go build -o bivouac ./cmd/bivouac
```

### 2. AWS環境を準備

次のものが必要です。

- Lambda MicroVMsが有効な対応リージョンのAWSアカウント
- イメージビルド用アーカイブを一時配置するS3バケット
- イメージビルド時にLambdaが引き受けるIAMロール
- S3およびLambda MicroVM APIへアクセスできるローカルAWS認証情報

必要な権限は [AWSの前提条件](#awsの前提条件) を参照してください。

### 3. 設定ファイルを作成

リリースアーカイブまたはリポジトリに含まれるサンプルをコピーします。

```sh
mkdir -p ~/.bivouac
cp config.example.jsonnet ~/.bivouac/config.jsonnet
```

Windowsのデフォルトパスは `%USERPROFILE%\.bivouac\config.jsonnet` です。
別の場所を使う場合は `BIVOUAC_CONFIG_DIR` または `--config` を指定します。

Terraformを使わない最小構成では、バケット名とロールARNを実際の値へ置き換えます。

```jsonnet
{
  region: 'ap-northeast-1',
  build_bucket: 'YOUR_BUILD_BUCKET',
  build_role_arn: 'arn:aws:iam::123456789012:role/bivouac-build-role',
  base_image_arn: 'arn:aws:lambda:%s:aws:microvm-image:al2023-1' % self.region,
  session_env: {
    PATH: '${AQUA_ROOT_DIR:-${XDG_DATA_HOME:-$HOME/.local/share}/aquaproj-aqua}/bin:$HOME/.local/share/mise/shims:$HOME/.local/bin:$PATH',
  },
  attach_shell: 'bash --login',
}
```

### 4. ビルドして起動

リリースアーカイブとリポジトリには参照用Dockerfileが含まれています。

```sh
bivouac build -t bivouac-base images/base
bivouac run --name dev bivouac-base
```

2つ目のコマンドはMicroVMを起動し、現在のディレクトリにaquaまたはmiseの設定があれば
プロビジョニングした後、対話シェルへ接続します。Ctrl-] でMicroVMを停止せずに
デタッチできます。

```sh
bivouac attach dev   # 再接続
bivouac rm dev       # MicroVMを終了
bivouac rmi bivouac-base
```

## AWSの前提条件

Lambda MicroVMsの対応リージョンは `us-east-1`、`us-east-2`、
`us-west-2`、`eu-west-1`、`ap-northeast-1` です。

ビルドロールには、`lambda.amazonaws.com` による `sts:AssumeRole` と
`sts:TagSession` を許可する信頼ポリシーが必要です。さらに、少なくとも一時配置した
ビルドアーカイブの読み取りおよびビルドログの書き込み権限が必要です。

```json
{
  "Version": "2012-10-17",
  "Statement": [
    {
      "Effect": "Allow",
      "Principal": { "Service": "lambda.amazonaws.com" },
      "Action": ["sts:AssumeRole", "sts:TagSession"]
    }
  ]
}
```

次のような権限ポリシーを付与します。

```json
{
  "Version": "2012-10-17",
  "Statement": [
    {
      "Effect": "Allow",
      "Action": "s3:GetObject",
      "Resource": "arn:aws:s3:::YOUR_BUILD_BUCKET/*"
    },
    {
      "Effect": "Allow",
      "Action": [
        "logs:CreateLogGroup",
        "logs:CreateLogStream",
        "logs:PutLogEvents"
      ],
      "Resource": "arn:aws:logs:*:*:*"
    }
  ]
}
```

AWS SDKのデフォルト認証情報チェーン（`AWS_PROFILE`、環境変数など）で選択される
ローカル認証情報には、次の権限が必要です。

- `bivouac build` が使用する `s3:PutObject`
- CLIが利用する `lambda` API。評価時は `lambda:*` が簡単ですが、本番利用では
  MicroVMイメージ、インスタンス、トークン、一覧取得の各操作へ絞り込んでください。
- 設定したビルドロールと任意の実行ロールに対する `iam:PassRole`
- `RunMicrovm` に渡すコネクターに対する `lambda:PassNetworkConnector`

bivouac自体は独自ネットワークコネクターを作成しません。`--egress-connector` を使う場合は、
別途作成したコネクターのARNを渡してください。デフォルトの `INTERNET_EGRESS`、
`SHELL_INGRESS`、`HTTP_INGRESS` はAWS管理です。

評価用の広いポリシーを最小権限へ変更するときは、AWSの
[Security and permissions](https://docs.aws.amazon.com/lambda/latest/dg/microvms-security.html)
を参照してください。

## 設定

デフォルトの設定ファイルは `~/.bivouac/config.jsonnet` です。
`BIVOUAC_CONFIG_DIR` を設定した場合は
`$BIVOUAC_CONFIG_DIR/config.jsonnet` を使用します。`--config` で特定のファイルを
指定することもできます。

Jsonnetの評価結果には `region`、`build_bucket`、`build_role_arn`、
`base_image_arn` が必要です。`execution_role_arn`、`session_env`、
`attach_shell` は任意です。完全な例は
[config.example.jsonnet](config.example.jsonnet) を参照してください。

標準Jsonnetに加えて、次のネイティブ関数を利用できます。

- `std.native('env')(name, default)`：環境変数を取得
- `std.native('must_env')(name)`：必須の環境変数を取得
- `std.native('tfstate')(address)`：`BIVOUAC_TFSTATE` で指定したTerraform stateから
  リソースまたはoutputを取得

`BIVOUAC_TFSTATE` にはローカルパスのほか、`s3://`、`gs://`、
`azurerm://`、Terraform Cloud/Enterpriseの `remote://` URLを指定できます。
読み取りには [tfstate-lookup](https://github.com/fujiwara/tfstate-lookup) を使用します。

### シェル環境

AWSの `SHELL_INGRESS` シェルは、MicroVMイメージの環境変数をすべて引き継ぐわけでは
ありません。bivouacは次の2段階で環境を設定します。

1. リモートシェルがbashの場合、`/proc/1/environ` からPID 1の環境を再エクスポート
2. `session_env` を適用し、指定されていれば `attach_shell` を実行

すべての接続セッションとプロビジョニングセッションで必要なPATHや環境変数は
`session_env` に設定してください。参照イメージのaqua・mise用PATHは設定例に含まれています。

## コマンド

```sh
# イメージをビルドまたは更新
bivouac build -t my-image path/to/context

# 起動して接続
bivouac run --name dev my-image

# バックグラウンドで起動
bivouac run --name dev -d my-image

# 再接続
bivouac attach dev

# インスタンスまたはイメージを一覧表示
bivouac ls
bivouac ls --images

# インスタンスまたはイメージを削除
bivouac rm dev
bivouac rmi my-image
```

`bivouac run` は現在のディレクトリから `aqua.yaml`/`aqua.yml` と
`.mise.toml`/`mise.toml`/`.config/mise/config.toml` を検出します。
別のファイルを使う場合は `--aqua` または `--mise` を指定します。どちらも見つからない
場合は、プロビジョニング用シェルセッションを開かずにMicroVMを起動します。

全コマンドで `--debug` を利用できます。AWS API、セッション、転送処理の詳細は出力しますが、
認証トークン、WebDAV認証情報、コマンドライン、環境変数の値はログに出しません。

### ファイル転送

`bivouac cp` はローカルマシンと起動中のMicroVMの間で通常ファイル1個を転送します。
先に `--http-ingress` を付けてMicroVMを起動してください。

```sh
bivouac run --name dev --http-ingress bivouac-base
bivouac cp ./local.tar.gz dev:/root/local.tar.gz
bivouac cp dev:/var/log/app.log ./app.log
```

各転送ではMicroVM内に一時的な `rclone serve webdav` プロセスを起動し、使い捨ての
WebDAV認証情報と短寿命のAWSポート限定トークンで保護します。`rclone` は
`/usr/local/bin/rclone` に必要で、参照イメージはこの場所へインストールします。

AWSのingress proxyはデフォルトでポート8080へ転送します。bivouacは
`X-aws-proxy-port: 8384` を送信し、8384番ポートだけに制限した認証トークンを取得します。
これはAWSが文書化している
[MicroVMのポートルーティング](https://docs.aws.amazon.com/lambda/latest/dg/microvms-launching.html#microvms-launching-port-routing)
に従った動作です。

## ローカル状態

bivouacは名前とMicroVMの対応を `~/.bivouac/state.json` に保存します。
`BIVOUAC_CONFIG_DIR` を設定した場合は `$BIVOUAC_CONFIG_DIR/state.json` です。
このファイルにはMicroVM IDとエンドポイントが含まれるため、リポジトリへコミットしないでください。

## 開発とリリース

テストを実行します。

```sh
go test ./...
```

公開せずにGoReleaser設定と全リリース成果物を検証できます。

```sh
goreleaser check
goreleaser release --snapshot --clean
```

`v0.1.0` のようなセマンティックバージョニングのタグをpushすると、GitHub Actionsの
リリースワークフローが起動します。テスト後に6つのOS・アーキテクチャ向けバイナリを
ビルドし、GitHub Releasesへアーカイブと `checksums.txt` を公開します。

現在のリリースバイナリはコード署名・notarizationを行っていません。ダウンロードした
ファイルのSHA-256ダイジェストを `checksums.txt` と比較してください。macOSやWindowsでは、
初回実行前に未署名バイナリの実行許可を求められる場合があります。

## ライセンス

[MIT](LICENSE)
