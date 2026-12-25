package casetemplate

func Builtin() []Template {
	makeTemplate := func(id, name, objective string, acceptance, checks []string) Template {
		return Template{
			SchemaVersion: 1, ID: id, Revision: 1, Name: name,
			Fields: []Field{{Key: "subject", Label: "対象", Required: true}},
			Title:  "{{subject}}の" + name, Objective: objective,
			Acceptance: acceptance, Checks: checks,
		}
	}
	return []Template{
		makeTemplate("development", "開発", "{{subject}}を実装し、仕様との一致を試験で示す", []string{
			"正常系の試験結果が仕様の期待値と一致する。",
			"不正入力の試験で仕様どおりのエラーを確認できる。",
			"既存の必須試験がすべて合格している。",
		}, []string{"仕様から正常系と異常系の入力と期待値を表にする", "試験を実行し、コマンドと結果を記録する"}),
		makeTemplate("research", "調査", "{{subject}}について根拠を追跡できる調査結果をまとめる", []string{
			"各結論に出典の該当箇所が示されている。",
			"各調査項目に確認済みか未確認かが記載されている。",
		}, []string{"各出典の該当箇所と結論を照合する", "調査項目一覧と報告書の確認状況を突き合わせる"}),
		makeTemplate("document", "資料作成", "{{subject}}を説明する資料を作成する", []string{
			"依頼された各項目に対応するページがある。",
			"資料中の数値が引用元の数値と一致する。",
			"配布形式で文字の見切れがない。",
		}, []string{"依頼項目とページ番号を対応付ける", "数値を引用元と照合する", "配布用ファイルを開いて全ページの表示を確認する"}),
		makeTemplate("web", "ウェブページ", "{{subject}}を紹介するウェブページを作成する", []string{
			"PC幅（1280px）で本文が画面内に収まる。",
			"スマートフォン幅（375px）で本文が画面内に収まる。",
			"利用者が確認していない実績を掲載しない。",
			"利用者が確認していない金額を掲載しない。",
			"公開前に利用者の承認を記録する。",
		}, []string{"幅1280pxと375pxで表示し、本文の左右端が読めることを画像に残す", "実績と金額を利用者の確認記録と照合する", "公開予定版と利用者が承認した版の一致を公開前に確認する"}),
	}
}
