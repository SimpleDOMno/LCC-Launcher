package launcher

// T-1056: translations of the installer, install location, uninstall, update-error and version-guard strings.
// The English text is the key (gettext style): Tr(lang, "Install folder"). A missing language or key returns the English text.
//
// NEEDS REVIEW: every row below was machine-translated by the worker (T-1056) and has not been checked by a native speaker.
// Japanese, Korean and Chinese are complete, but the Linux launcher (Gio, Go fonts) has no CJK glyphs, so on Linux
// languageFromLocale never selects them (see docs/tech/launcher-linux.md); Windows draws them with the system font.
const InstallTextNeedsReview = true

// installTrOrder is the column order of installTable after the English key.
var installTrOrder = []string{"de", "fr", "es", "pt-BR", "ja", "ko", "zh-CN", "ru"}

var installTable = [][]string{
	{"INSTALL HEX & HAGGLE", "HEX & HAGGLE INSTALLIEREN", "INSTALLER HEX & HAGGLE", "INSTALAR HEX & HAGGLE", "INSTALAR HEX & HAGGLE", "HEX & HAGGLE をインストール", "HEX & HAGGLE 설치", "安装 HEX & HAGGLE", "УСТАНОВКА HEX & HAGGLE"},
	{"MOVE TO A NEW FOLDER", "IN EINEN NEUEN ORDNER VERSCHIEBEN", "DÉPLACER VERS UN NOUVEAU DOSSIER", "MOVER A UNA CARPETA NUEVA", "MOVER PARA UMA PASTA NOVA", "新しいフォルダーへ移動", "새 폴더로 이동", "移动到新文件夹", "ПЕРЕНОС В НОВУЮ ПАПКУ"},
	{"Install folder", "Installationsordner", "Dossier d'installation", "Carpeta de instalación", "Pasta de instalação", "インストール先フォルダー", "설치 폴더", "安装文件夹", "Папка установки"},
	{"Type or paste a folder path", "Ordnerpfad eingeben oder einfügen", "Saisis ou colle un chemin de dossier", "Escribe o pega la ruta de una carpeta", "Digite ou cole o caminho de uma pasta", "フォルダーのパスを入力または貼り付け", "폴더 경로를 입력하거나 붙여넣기", "输入或粘贴文件夹路径", "Введите или вставьте путь к папке"},
	{"Browse...", "Durchsuchen...", "Parcourir...", "Examinar...", "Procurar...", "参照...", "찾아보기...", "浏览...", "Обзор..."},
	{"checking...", "wird geprüft...", "vérification...", "comprobando...", "verificando...", "確認中...", "확인 중...", "正在检查...", "проверка..."},
	{"%s (the game and launcher move there)", "%s (Spiel und Launcher werden dorthin verschoben)", "%s (le jeu et le lanceur y sont déplacés)", "%s (el juego y el lanzador se mueven allí)", "%s (o jogo e o launcher são movidos para lá)", "%s（ゲームとランチャーを移動します）", "%s (게임과 런처가 그곳으로 이동합니다)", "%s（游戏和启动器将移动到那里）", "%s (игра и лаунчер переедут туда)"},
	{"about %s", "etwa %s", "environ %s", "unos %s", "cerca de %s", "約 %s", "약 %s", "约 %s", "около %s"},
	{"nothing new to download", "nichts Neues herunterzuladen", "rien de nouveau à télécharger", "nada nuevo que descargar", "nada novo para baixar", "新しくダウンロードするものはありません", "새로 다운로드할 것이 없어요", "没有需要下载的新内容", "ничего нового скачивать не нужно"},
	{"unknown", "unbekannt", "inconnu", "desconocido", "desconhecido", "不明", "알 수 없음", "未知", "неизвестно"},
	{"Free space: %s      Needs: %s", "Freier Platz: %s      Benötigt: %s", "Espace libre : %s      Requis : %s", "Espacio libre: %s      Necesario: %s", "Espaço livre: %s      Necessário: %s", "空き容量: %s      必要: %s", "여유 공간: %s      필요: %s", "可用空间：%s      需要：%s", "Свободно: %s      Нужно: %s"},
	{"Desktop shortcut", "Desktop-Verknüpfung", "Raccourci sur le bureau", "Acceso directo en el escritorio", "Atalho na área de trabalho", "デスクトップのショートカット", "바탕 화면 바로가기", "桌面快捷方式", "Ярлык на рабочем столе"},
	{"Start menu entry", "Startmenü-Eintrag", "Entrée du menu Démarrer", "Entrada en el menú Inicio", "Entrada no menu Iniciar", "スタートメニューの項目", "시작 메뉴 항목", "开始菜单项", "Пункт в меню «Пуск»"},
	{"Applications menu entry (also gives the Uninstall action)", "Eintrag im Anwendungsmenü (mit Aktion Deinstallieren)", "Entrée du menu des applications (ajoute aussi l'action Désinstaller)", "Entrada en el menú de aplicaciones (añade también la acción Desinstalar)", "Entrada no menu de aplicativos (inclui a ação Desinstalar)", "アプリケーションメニューの項目（アンインストール操作も追加）", "응용 프로그램 메뉴 항목 (제거 동작도 추가)", "应用程序菜单项（同时提供卸载操作）", "Пункт в меню приложений (добавляет и действие «Удалить»)"},
	{"Move my existing game (%s) here instead of downloading it again", "Mein vorhandenes Spiel (%s) hierher verschieben statt neu herunterladen", "Déplacer mon jeu existant (%s) ici au lieu de le retélécharger", "Mover mi juego existente (%s) aquí en vez de descargarlo de nuevo", "Mover meu jogo existente (%s) para cá em vez de baixar de novo", "既存のゲーム（%s）を再ダウンロードせずここに移動する", "기존 게임(%s)을 다시 받지 않고 여기로 이동", "将现有游戏（%s）移动到此处，而不是重新下载", "Перенести сюда мою установленную игру (%s), а не скачивать заново"},
	{"Install", "Installieren", "Installer", "Instalar", "Instalar", "インストール", "설치", "安装", "Установить"},
	{"Run from here instead", "Stattdessen von hier starten", "Lancer d'ici à la place", "Ejecutar desde aquí", "Executar daqui", "ここから実行する", "여기서 바로 실행", "改为在此运行", "Запустить отсюда"},
	{"Move here", "Hierher verschieben", "Déplacer ici", "Mover aquí", "Mover para cá", "ここに移動", "여기로 이동", "移动到此处", "Перенести сюда"},
	{"Cancel", "Abbrechen", "Annuler", "Cancelar", "Cancelar", "キャンセル", "취소", "取消", "Отмена"},
	{"UNINSTALL HEX & HAGGLE", "HEX & HAGGLE DEINSTALLIEREN", "DÉSINSTALLER HEX & HAGGLE", "DESINSTALAR HEX & HAGGLE", "DESINSTALAR HEX & HAGGLE", "HEX & HAGGLE をアンインストール", "HEX & HAGGLE 제거", "卸载 HEX & HAGGLE", "УДАЛЕНИЕ HEX & HAGGLE"},
	{"This removes the game, the launcher and its shortcuts from:", "Dies entfernt das Spiel, den Launcher und die Verknüpfungen aus:", "Cela supprime le jeu, le lanceur et ses raccourcis de :", "Esto elimina el juego, el lanzador y sus accesos directos de:", "Isso remove o jogo, o launcher e os atalhos de:", "ゲーム、ランチャー、ショートカットを次の場所から削除します:", "다음 위치에서 게임, 런처, 바로가기를 삭제합니다:", "这将从以下位置删除游戏、启动器及其快捷方式：", "Будут удалены игра, лаунчер и ярлыки из:"},
	{"This removes the game and its shortcuts from:", "Dies entfernt das Spiel und die Verknüpfungen aus:", "Cela supprime le jeu et ses raccourcis de :", "Esto elimina el juego y sus accesos directos de:", "Isso remove o jogo e os atalhos de:", "ゲームとショートカットを次の場所から削除します:", "다음 위치에서 게임과 바로가기를 삭제합니다:", "这将从以下位置删除游戏及其快捷方式：", "Будут удалены игра и ярлыки из:"},
	{"The launcher file stays; delete it yourself afterwards.", "Die Launcher-Datei bleibt erhalten; lösche sie danach selbst.", "Le fichier du lanceur reste ; supprimez-le ensuite vous-même.", "El archivo del lanzador se queda; bórralo tú después.", "O arquivo do launcher permanece; apague-o você mesmo depois.", "ランチャーのファイルは残ります。あとで自分で削除してください。", "런처 파일은 남습니다. 나중에 직접 삭제하세요.", "启动器文件会保留，之后请自行删除。", "Файл лаунчера останется; удалите его потом сами."},
	{"Your settings, tester ID and saved games are kept unless you tick the box.", "Einstellungen, Tester-ID und Spielstände bleiben erhalten, außer du setzt das Häkchen.", "Tes réglages, ton ID testeur et tes sauvegardes sont conservés sauf si tu coches la case.", "Tus ajustes, ID de probador y partidas guardadas se conservan salvo que marques la casilla.", "Suas configurações, ID de teste e jogos salvos são mantidos, a menos que você marque a caixa.", "チェックしない限り、設定、テスター ID、セーブデータは残ります。", "체크하지 않으면 설정, 테스터 ID, 저장된 게임은 그대로 유지돼요.", "除非勾选此项，否则会保留你的设置、测试员 ID 和存档。", "Настройки, ID тестера и сохранения останутся, если не поставить галочку."},
	{"Also delete settings and saved games", "Auch Einstellungen und Spielstände löschen", "Supprimer aussi les réglages et les sauvegardes", "Eliminar también ajustes y partidas guardadas", "Excluir também configurações e jogos salvos", "設定とセーブデータも削除する", "설정과 저장된 게임도 삭제", "同时删除设置和存档", "Удалить также настройки и сохранения"},
	{"Uninstall", "Deinstallieren", "Désinstaller", "Desinstalar", "Desinstalar", "アンインストール", "제거", "卸载", "Удалить"},
	{"%s of %s", "%s von %s", "%s sur %s", "%s de %s", "%s de %s", "%s / %s", "%s / %s", "%s / %s", "%s из %s"},
	{"Hex & Haggle is running from where the launcher file is; it is not installed.", "Hex & Haggle läuft vom Ort der Launcher-Datei und ist nicht installiert.", "Hex & Haggle s'exécute depuis l'emplacement du fichier du lanceur ; il n'est pas installé.", "Hex & Haggle se ejecuta desde donde está el archivo del lanzador; no está instalado.", "O Hex & Haggle roda de onde está o arquivo do launcher; não está instalado.", "Hex & Haggle はランチャーファイルの場所から動いており、インストールされていません。", "Hex & Haggle은 런처 파일이 있는 곳에서 실행 중이며 설치되지 않았어요.", "Hex & Haggle 正从启动器文件所在位置运行，并未安装。", "Hex & Haggle запущена из папки с файлом лаунчера и не установлена."},
	{"Install it to choose a folder, get shortcuts and a normal Uninstall entry.", "Installiere es, um einen Ordner zu wählen, Verknüpfungen und einen normalen Deinstallations-Eintrag zu erhalten.", "Installe-le pour choisir un dossier, obtenir des raccourcis et une entrée de désinstallation normale.", "Instálalo para elegir carpeta, tener accesos directos y una entrada normal de desinstalación.", "Instale para escolher uma pasta, ter atalhos e uma entrada normal de desinstalação.", "インストールすると、フォルダーの選択、ショートカット、通常のアンインストール項目が使えます。", "설치하면 폴더 선택, 바로가기, 일반 제거 항목을 사용할 수 있어요.", "安装后可选择文件夹，并获得快捷方式和标准的卸载项。", "Установите, чтобы выбрать папку, получить ярлыки и обычный пункт удаления."},
	{"Install...", "Installieren...", "Installer...", "Instalar...", "Instalar...", "インストール...", "설치...", "安装...", "Установить..."},
	{"calculating...", "wird berechnet...", "calcul...", "calculando...", "calculando...", "計算中...", "계산 중...", "正在计算...", "подсчёт..."},
	{"Hex & Haggle is installed in:", "Hex & Haggle ist installiert in:", "Hex & Haggle est installé dans :", "Hex & Haggle está instalado en:", "O Hex & Haggle está instalado em:", "Hex & Haggle のインストール先:", "Hex & Haggle 설치 위치:", "Hex & Haggle 安装在：", "Hex & Haggle установлена в:"},
	{"Size: %s      Free space: %s", "Größe: %s      Freier Platz: %s", "Taille : %s      Espace libre : %s", "Tamaño: %s      Espacio libre: %s", "Tamanho: %s      Espaço livre: %s", "サイズ: %s      空き容量: %s", "크기: %s      여유 공간: %s", "大小：%s      可用空间：%s", "Размер: %s      Свободно: %s"},
	{"Change...", "Ändern...", "Changer...", "Cambiar...", "Alterar...", "変更...", "변경...", "更改...", "Изменить..."},
	{"Open folder", "Ordner öffnen", "Ouvrir le dossier", "Abrir carpeta", "Abrir pasta", "フォルダーを開く", "폴더 열기", "打开文件夹", "Открыть папку"},
	{"Change... moves the launcher and the game to another folder. Settings stay where they are.", "Ändern... verschiebt Launcher und Spiel in einen anderen Ordner. Einstellungen bleiben, wo sie sind.", "Changer... déplace le lanceur et le jeu vers un autre dossier. Les réglages restent en place.", "Cambiar... mueve el lanzador y el juego a otra carpeta. Los ajustes se quedan donde están.", "Alterar... move o launcher e o jogo para outra pasta. As configurações ficam onde estão.", "「変更...」でランチャーとゲームを別のフォルダーへ移動します。設定はそのままです。", "변경...은 런처와 게임을 다른 폴더로 옮겨요. 설정은 그대로 남아요.", "“更改...”会把启动器和游戏移动到另一个文件夹，设置保持不变。", "«Изменить...» переносит лаунчер и игру в другую папку. Настройки остаются на месте."},
	{"Install location", "Installationsort", "Emplacement d'installation", "Ubicación de instalación", "Local de instalação", "インストール場所", "설치 위치", "安装位置", "Место установки"},
	{"Delete the downloaded file?", "Die heruntergeladene Datei löschen?", "Supprimer le fichier téléchargé ?", "¿Eliminar el archivo descargado?", "Excluir o arquivo baixado?", "ダウンロードしたファイルを削除しますか？", "다운로드한 파일을 삭제할까요?", "要删除下载的文件吗？", "Удалить скачанный файл?"},
	{"Delete it", "Löschen", "Supprimer", "Eliminar", "Excluir", "削除する", "삭제", "删除", "Удалить"},
	{"Keep it", "Behalten", "Garder", "Conservar", "Manter", "残す", "유지", "保留", "Оставить"},
	{"No folder picker found (install zenity or kdialog); type the path instead.", "Keine Ordnerauswahl gefunden (installiere zenity oder kdialog); gib den Pfad stattdessen ein.", "Aucun sélecteur de dossier trouvé (installe zenity ou kdialog) ; saisis le chemin à la place.", "No se encontró selector de carpetas (instala zenity o kdialog); escribe la ruta.", "Nenhum seletor de pastas encontrado (instale zenity ou kdialog); digite o caminho.", "フォルダー選択ツールが見つかりません（zenity か kdialog を入れてください）。パスを直接入力してください。", "폴더 선택 도구를 찾을 수 없어요(zenity 또는 kdialog 설치). 경로를 직접 입력하세요.", "未找到文件夹选择器（请安装 zenity 或 kdialog），请直接输入路径。", "Выбор папки недоступен (установите zenity или kdialog); введите путь вручную."},
	{"Installing Hex & Haggle...", "Hex & Haggle wird installiert...", "Installation de Hex & Haggle...", "Instalando Hex & Haggle...", "Instalando o Hex & Haggle...", "Hex & Haggle をインストール中...", "Hex & Haggle 설치 중...", "正在安装 Hex & Haggle...", "Установка Hex & Haggle..."},
	{"Moving your existing game...", "Dein vorhandenes Spiel wird verschoben...", "Déplacement de ton jeu existant...", "Moviendo tu juego existente...", "Movendo seu jogo existente...", "既存のゲームを移動中...", "기존 게임을 이동하는 중...", "正在移动现有游戏...", "Перенос установленной игры..."},
	{"Moving Hex & Haggle...", "Hex & Haggle wird verschoben...", "Déplacement de Hex & Haggle...", "Moviendo Hex & Haggle...", "Movendo o Hex & Haggle...", "Hex & Haggle を移動中...", "Hex & Haggle 이동 중...", "正在移动 Hex & Haggle...", "Перенос Hex & Haggle..."},
	{"Moving the game...", "Das Spiel wird verschoben...", "Déplacement du jeu...", "Moviendo el juego...", "Movendo o jogo...", "ゲームを移動中...", "게임 이동 중...", "正在移动游戏...", "Перенос игры..."},
	{"Uninstalling Hex & Haggle...", "Hex & Haggle wird deinstalliert...", "Désinstallation de Hex & Haggle...", "Desinstalando Hex & Haggle...", "Desinstalando o Hex & Haggle...", "Hex & Haggle をアンインストール中...", "Hex & Haggle 제거 중...", "正在卸载 Hex & Haggle...", "Удаление Hex & Haggle..."},
	{"Continuing the move to %s...", "Verschieben nach %s wird fortgesetzt...", "Reprise du déplacement vers %s...", "Continuando el movimiento a %s...", "Continuando a mudança para %s...", "%s への移動を再開中...", "%s(으)로 이동을 이어가는 중...", "正在继续移动到 %s...", "Продолжаем перенос в %s..."},
	{"Continuing the move...", "Verschieben wird fortgesetzt...", "Reprise du déplacement...", "Continuando el movimiento...", "Continuando a mudança...", "移動を再開中...", "이동을 이어가는 중...", "正在继续移动...", "Продолжаем перенос..."},
	{"that is already the install folder", "das ist bereits der Installationsordner", "c'est déjà le dossier d'installation", "esa ya es la carpeta de instalación", "essa já é a pasta de instalação", "すでにインストール先のフォルダーです", "이미 설치 폴더예요", "这已经是安装文件夹了", "это уже папка установки"},
	{"the new folder can't be inside the old one", "der neue Ordner darf nicht im alten liegen", "le nouveau dossier ne peut pas être dans l'ancien", "la carpeta nueva no puede estar dentro de la antigua", "a nova pasta não pode ficar dentro da antiga", "新しいフォルダーを古いフォルダーの中に置くことはできません", "새 폴더는 기존 폴더 안에 둘 수 없어요", "新文件夹不能位于旧文件夹内", "новая папка не может быть внутри старой"},
	{"the new folder can't contain the old one", "der neue Ordner darf den alten nicht enthalten", "le nouveau dossier ne peut pas contenir l'ancien", "la carpeta nueva no puede contener la antigua", "a nova pasta não pode conter a antiga", "新しいフォルダーが古いフォルダーを含むことはできません", "새 폴더가 기존 폴더를 포함할 수 없어요", "新文件夹不能包含旧文件夹", "новая папка не может содержать старую"},
	{"wait until the update has finished and the game is closed", "warte, bis das Update fertig und das Spiel geschlossen ist", "attends la fin de la mise à jour et la fermeture du jeu", "espera a que termine la actualización y se cierre el juego", "aguarde a atualização terminar e o jogo ser fechado", "アップデートが終わり、ゲームが閉じるまでお待ちください", "업데이트가 끝나고 게임이 닫힐 때까지 기다려 주세요", "请等待更新完成并关闭游戏", "дождитесь конца обновления и закройте игру"},
	{"choose a folder", "wähle einen Ordner", "choisis un dossier", "elige una carpeta", "escolha uma pasta", "フォルダーを選んでください", "폴더를 선택하세요", "请选择文件夹", "выберите папку"},
	{"the folder must be a full path", "der Ordner muss ein vollständiger Pfad sein", "le dossier doit être un chemin complet", "la carpeta debe ser una ruta completa", "a pasta deve ser um caminho completo", "フォルダーはフルパスで指定してください", "폴더는 전체 경로여야 해요", "文件夹必须是完整路径", "нужен полный путь к папке"},
	{"choose a folder, not the top of a drive", "wähle einen Ordner, nicht die oberste Ebene eines Laufwerks", "choisis un dossier, pas la racine d'un disque", "elige una carpeta, no la raíz de una unidad", "escolha uma pasta, não a raiz de uma unidade", "ドライブの最上位ではなくフォルダーを選んでください", "드라이브 최상위가 아닌 폴더를 선택하세요", "请选择文件夹，而不是驱动器根目录", "выберите папку, а не корень диска"},
	{"the Downloads folder itself can't be used, choose or create a folder inside it or elsewhere", "der Downloads-Ordner selbst ist nicht erlaubt; wähle oder erstelle einen Ordner darin oder anderswo", "le dossier Téléchargements lui-même ne convient pas ; choisis ou crée un dossier dedans ou ailleurs", "no se puede usar la carpeta Descargas en sí; elige o crea una carpeta dentro o en otro sitio", "a própria pasta Downloads não pode ser usada; escolha ou crie uma pasta dentro dela ou em outro lugar", "ダウンロードフォルダー自体は使えません。その中か別の場所にフォルダーを選ぶか作成してください", "다운로드 폴더 자체는 쓸 수 없어요. 그 안이나 다른 곳에 폴더를 선택하거나 만드세요", "不能直接使用“下载”文件夹，请在其中或其他位置选择或新建文件夹", "саму папку «Загрузки» использовать нельзя; выберите или создайте папку внутри неё или в другом месте"},
	{"choose a folder inside your home folder, not the home folder itself", "wähle einen Ordner in deinem Home-Verzeichnis, nicht das Home-Verzeichnis selbst", "choisis un dossier dans ton dossier personnel, pas le dossier personnel lui-même", "elige una carpeta dentro de tu carpeta personal, no la carpeta personal en sí", "escolha uma pasta dentro da sua pasta pessoal, não a pasta pessoal em si", "ホームフォルダー自体ではなく、その中のフォルダーを選んでください", "홈 폴더 자체가 아닌 그 안의 폴더를 선택하세요", "请选择主文件夹内的文件夹，而不是主文件夹本身", "выберите папку внутри домашней папки, а не её саму"},
	{"that path is a file, not a folder", "dieser Pfad ist eine Datei, kein Ordner", "ce chemin est un fichier, pas un dossier", "esa ruta es un archivo, no una carpeta", "esse caminho é um arquivo, não uma pasta", "このパスはフォルダーではなくファイルです", "이 경로는 폴더가 아니라 파일이에요", "该路径是文件，不是文件夹", "это путь к файлу, а не к папке"},
	{"Could not update: %s", "Update fehlgeschlagen: %s", "Mise à jour impossible : %s", "No se pudo actualizar: %s", "Não foi possível atualizar: %s", "更新できませんでした: %s", "업데이트하지 못했어요: %s", "无法更新：%s", "Не удалось обновить: %s"},
	{"Could not update to %s: %s", "Update auf %s fehlgeschlagen: %s", "Mise à jour vers %s impossible : %s", "No se pudo actualizar a %s: %s", "Não foi possível atualizar para %s: %s", "%s への更新に失敗しました: %s", "%s(으)로 업데이트하지 못했어요: %s", "无法更新到 %s：%s", "Не удалось обновить до %s: %s"},
	{" (retrying in 30 s; details: launcher.log)", " (neuer Versuch in 30 s; Details: launcher.log)", " (nouvel essai dans 30 s ; détails : launcher.log)", " (reintento en 30 s; detalles: launcher.log)", " (nova tentativa em 30 s; detalhes: launcher.log)", "（30 秒後に再試行します。詳細: launcher.log）", " (30초 후 다시 시도해요. 자세한 내용: launcher.log)", "（30 秒后重试；详情见 launcher.log）", " (повтор через 30 с; подробности: launcher.log)"},
	{"Your friend is on %s, you are on %s – update first", "Dein Freund hat %s, du hast %s – aktualisiere zuerst", "Ton ami est en %s, toi en %s – mets à jour d'abord", "Tu amigo tiene %s, tú tienes %s – actualiza primero", "Seu amigo está na %s, você está na %s – atualize primeiro", "友だちは %s、あなたは %s です – 先に更新してください", "친구는 %s, 나는 %s이에요 – 먼저 업데이트하세요", "你的好友版本是 %s，你的是 %s – 请先更新", "У друга %s, у вас %s – сначала обновитесь"},
	// T-1342: time left under the whole-update progress bar ("123 MB of 450 MB  -  4.2 MB/s  -  about 1 min left").
	{"less than a minute left", "weniger als eine Minute übrig", "moins d'une minute restante", "menos de un minuto restante", "menos de um minuto restante", "残り1分未満", "1분 미만 남음", "剩余不到 1 分钟", "осталось меньше минуты"},
	{"about %s min left", "noch etwa %s Min.", "environ %s min restantes", "unos %s min restantes", "cerca de %s min restantes", "残り約 %s 分", "약 %s분 남음", "剩余约 %s 分钟", "осталось около %s мин"},
	{"about %s h left", "noch etwa %s Std.", "environ %s h restantes", "unas %s h restantes", "cerca de %s h restantes", "残り約 %s 時間", "약 %s시간 남음", "剩余约 %s 小时", "осталось около %s ч"},
	{"about %s h %s min left", "noch etwa %s Std. %s Min.", "environ %s h %s min restantes", "unas %s h %s min restantes", "cerca de %s h %s min restantes", "残り約 %s 時間 %s 分", "약 %s시간 %s분 남음", "剩余约 %s 小时 %s 分钟", "осталось около %s ч %s мин"},
}

var installIndex = func() map[string]map[string]string {
	m := map[string]map[string]string{}
	for _, row := range installTable {
		for i, lang := range installTrOrder {
			if i+1 < len(row) {
				if m[lang] == nil {
					m[lang] = map[string]string{}
				}
				m[lang][row[0]] = row[i+1]
			}
		}
	}
	return m
}()

// Tr returns the translation of the English installer string en for the language code, or en itself.
func Tr(lang, en string) string {
	if v, ok := installIndex[lang][en]; ok && v != "" {
		return v
	}
	if v, ok := tutorialIndex[lang][en]; ok && v != "" {
		return v
	}
	return en
}

// TrCount reports how many strings are translated for the language (tests).
func TrCount(lang string) int { return len(installIndex[lang]) }
