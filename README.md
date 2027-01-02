# tgrelay

Bot Telegram viết bằng Go, chuyển tiếp tin nhắn giữa các chat, có menu cấu hình bằng nút bấm.

- **Relay**: mọi tin trong chat nguồn được chuyển sang một hoặc nhiều chat đích. Lưu vào `relays.json` nên restart không mất.
- **Một lần**: reply vào tin muốn chuyển rồi gõ `/fwd <chat_id>`.
- **Menu**: `/settings` mở bảng nút để thêm, xoá, đổi kiểu và đặt filter, không cần nhớ lệnh.
- **Filter**: mỗi relay có danh sách từ khoá bắt buộc và từ khoá loại trừ, so khớp không phân biệt hoa thường trên text hoặc caption.
- **Kiểu chuyển**: `forward` giữ tên người gửi gốc, `copy` gửi lại như tin mới không có nhãn "forwarded from".
- **Album**: gom theo `media_group_id` rồi chuyển bằng `forwardMessages`, cả bộ ảnh sang bên kia vẫn là một album.
- **Forum topic**: mỗi relay lọc được theo topic nguồn và chọn topic đích.

## Yêu cầu

- Go 1.26 trở lên
- Bot token từ [@BotFather](https://t.me/BotFather)

## Chuẩn bị bot

1. `@BotFather` → `/newbot` → lấy token.
2. **Bắt buộc với group**: mặc định bot ở chế độ privacy nên chỉ thấy lệnh, không thấy tin thường. Chọn một trong hai:
   - `/setprivacy` trong BotFather → chọn bot → **Disable**, hoặc
   - thêm bot làm admin của group.
3. Thêm bot vào chat nguồn và mọi chat đích.

### Group private

Group private và supergroup private dùng được y như group thường. Chat id của chúng là số âm, thường bắt đầu bằng `-100`. Cách lấy: thêm bot vào group, gõ `/id`, bot trả về số đó. Không cần group phải public, không cần username.

Với channel thì bot phải là admin mới đọc được tin.

## Chạy

```bash
export BOT_TOKEN="123456:ABC..."
go run . -config relays.json
```

Build:

```bash
go build -o tgrelay .
./tgrelay -config relays.json
```

## Menu `/settings`

```
➕ Thêm relay     📋 Danh sách
❓ Trợ giúp
```

Chọn một relay trong danh sách sẽ ra:

```
Đổi kiểu: forward / copy
Từ khoá bắt buộc      Từ khoá loại trừ
Nguồn: mọi topic
Đích: mặc định
🗑 Xoá relay này
« Quay lại
```

Bấm "Thêm relay" hoặc một ô từ khoá thì bot chờ tin nhắn tiếp theo, nên gõ thẳng số hoặc danh sách từ khoá cách nhau bằng dấu phẩy. Gửi dấu trừ để xoá hết từ khoá.

### Forum topic

Bot xử lý được supergroup có bật Topics. Mỗi relay có hai con số riêng:

- **Topic nguồn**: chỉ tin trong topic đó mới được chuyển. Để `0` là nhận mọi topic.
- **Topic đích**: tin được gửi vào topic đó ở chat đích. Để `0` là topic mặc định.

Cách lấy số: vào đúng topic, gõ `/id`, bot trả về cả `chat id` và `topic id`.

## Deploy lên Render hoặc Koyeb

Trong repo có sẵn `Dockerfile` và `render.yaml`. Cả hai nền tảng đều chạy được bằng cách trỏ vào repo và chọn build bằng Dockerfile.

- Biến môi trường bắt buộc: `BOT_TOKEN`.
- Health check: `/healthz` trả `200 ok`. Trang `/` trả JSON vài con số (uptime, số nguồn, số rule), **không** có chat id, vì trang này có thể công khai.
- `CONFIG_PATH` mặc định là `/data/relays.json` trong image. Trỏ nó vào ổ persistent nếu nền tảng có gắn ổ.

### Giữ cấu hình bằng gist

Vì ổ đĩa trên PaaS thường bị xoá mỗi lần deploy, bot có thể tự đồng bộ `relays.json` lên một **gist private**. Bật bằng biến môi trường, không cần ổ persistent.

1. Tạo một gist private, nội dung gì cũng được. Lấy id ở cuối URL.
2. Tạo token GitHub chỉ có quyền **gist** (fine-grained: chỉ scope Gists; classic: chỉ tick `gist`). Đừng dùng token có quyền repo.
3. Đặt biến môi trường:

| Biến | Việc |
|---|---|
| `GIST_ID` | id của gist |
| `GIST_TOKEN` | token có quyền gist |
| `GIST_FILENAME` | tên file trong gist, mặc định `relays.json` |
| `GIST_DEBOUNCE_SECONDS` | gom thay đổi trong bao lâu trước khi ghi, mặc định `3` |

Cách chạy: lúc khởi động bot đọc gist và dùng nội dung đó làm cấu hình; sau mỗi lần đổi rule thì ghi lại sau vài giây, nên một loạt thay đổi thành một lần ghi. Gist lỗi hoặc mất mạng thì bot vẫn chạy bằng file local, lần ghi đó được giữ lại và thử lại vài lượt trước khi bỏ cuộc, nên không mất thay đổi chỉ vì một lần mạng hỏng.

Lưu ý: token nằm trong biến môi trường của nền tảng, nên chỉ cấp đúng quyền gist và đúng một gist. Nếu token lộ, người khác sửa được cấu hình của bot, tức là đổi được tin nhắn đi đâu.

Ba điều phải biết trước khi trả tiền cho ai:

1. **Ổ đĩa thường là tạm.** Gói free của Render không có persistent disk, nên mỗi lần deploy lại là mất sạch relay. Muốn giữ thì gắn disk (thường là gói trả tiền) và trỏ `CONFIG_PATH` vào đó.
2. **Gói free hay ngủ.** Web service free thường bị sleep khi không có request HTTP, mà bot Telegram thì chỉ gọi ra ngoài chứ không nhận request. Bot ngủ là bỏ tin. Kiểm tra điều kiện gói hiện tại của nền tảng trước khi dựa vào nó, hoặc dùng background worker / VPS nếu cần chạy liên tục.
3. **Một instance thôi.** Chạy hai bản cùng token là hai bot cùng getUpdates, chúng giành update của nhau và tin bị mất.

## Lệnh

| Lệnh | Việc |
|---|---|
| `/settings` | Mở menu cấu hình |
| `/id` | In chat id của chat hiện tại |
| `/relay <target>` | Chuyển mọi tin ở chat này sang `<target>` |
| `/relay <src> <dst>` | Chuyển từ `<src>` sang `<dst>` |
| `/unrelay` | Ngừng chuyển tiếp chat này |
| `/unrelay <target>` | Ngừng chuyển sang `<target>` |
| `/fwd [target]` | Chuyển tiếp tin đang reply, mặc định sang chat hiện tại |
| `/list` | Xem toàn bộ cấu hình |
| `/help` | Trợ giúp |

## File cấu hình

Bot tự ghi `relays.json` khi bạn thêm relay đầu tiên. Trước đó file chưa tồn tại, và bot vẫn khởi động bình thường với danh sách rỗng.

File này bị `.gitignore` chặn vì nó chứa chat id thật. Muốn xem cấu trúc thì mở `relays.example.json`:

```json
{
  "relays": {
    "-1001234567890": [
      { "target": -1009876543210 },
      { "target": 42, "copy": true, "include": ["release", "deploy"], "exclude": ["draft"] },
      { "target": -1009876543210, "source_thread": 12, "target_thread": 34 }
    ]
  }
}
```

Ghi bằng file tạm rồi rename, nên crash giữa lúc ghi không để lại file hỏng.

## Giới hạn cần biết

- **Bot API chỉ thấy chat mà bot ở trong.** Muốn chuyển từ chat bất kỳ mà không thêm bot vào thì phải dùng userbot MTProto (ví dụ `gotd/td`), chạy bằng danh tính cá nhân và có rủi ro bị hạn chế tài khoản.
- **Topic phải khai báo tay**: bot không tự suy ra topic đích từ topic nguồn, vì hai bên thường đánh số khác nhau. Cần chuyển topic 12 sang topic 34 thì đặt cả hai.
- **Nội dung bảo vệ** (`protect_content`) không chuyển tiếp được, lỗi được log lại.
- **Album ở chế độ copy** sẽ rời thành từng tin vì Telegram không có API copy theo lô; chế độ forward giữ nguyên album.
- **Bot không thấy tin cũ** trước lúc được thêm vào.
- **Ai trong group cũng điều khiển được bot.** Nếu group đông người, thêm danh sách admin id vào `onUpdate` trước khi xử lý lệnh.
- **Đừng cấu hình vòng** giữa hai chat, hai bot trỏ vào nhau sẽ lặp vô hạn.

## Cấu trúc

| File | Việc |
|---|---|
| `main.go` | Khởi động, định tuyến update, các lệnh |
| `menu.go` | Menu inline keyboard và các màn hình cấu hình |
| `store.go` | Rule, lưu xuống JSON |
| `filter.go` | So khớp từ khoá, tách từ khoá |
| `album.go` | Gom album theo `media_group_id` |

```bash
go test ./...
```
