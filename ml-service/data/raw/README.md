# Dữ liệu thô (User Story)

File trong thư mục này giữ **nguyên như bản gốc tải về**, không sửa. Mọi bước làm sạch, lọc, gán nhãn đều ghi ra
`data/interim/` hoặc `data/processed/`, để luôn truy ngược được về bản gốc.

| Thư mục / file | Nguồn | Lĩnh vực | Số câu | Giấy phép |
|---|---|---|---|---|
| `user_stories_ecommerce.json` | CrUISE-AC (Zenodo 12754330) | thương mại điện tử: 3 cửa hàng sách trực tuyến | 307 | CC BY 4.0 |
| `user_stories_cms.json` | tự xây dựng | hệ quản trị nội dung (CMS) | 34 | — |
| `dalpiaz/` (22 file `gNN-*.txt`) | Dalpiaz, *Requirements data sets (user stories)* (Zenodo 13880060) | hành chính công, dữ liệu nghiên cứu, thư viện, lưu trữ, sự kiện, trại hè, chăm sóc người cao tuổi… | 1.669 | CC BY 4.0 |
| `library-restaurant/library-management.txt` | SCOUT user experiments (Zenodo 7529130) | quản lý thư viện | 383 dòng | CC BY 4.0 |
| `library-restaurant/restaurant-management.txt` | SCOUT user experiments (Zenodo 7529130) | quản lý nhà hàng | 388 dòng | CC BY 4.0 |

## Lĩnh vực của 22 dự án Dalpiaz

| File | Dự án | Lĩnh vực |
|---|---|---|
| g02-federalspending | US federal spending data (DAIMS / Data Broker) | hành chính công |
| g03-loudoun | Loudoun County LandMARC (quản lý đất đai) | hành chính công |
| g04-recycling | bản đồ điểm tái chế | dịch vụ công |
| g05-openspending | OpenSpending (minh bạch ngân sách) | hành chính công |
| g08-frictionless | Frictionless Data | dữ liệu nghiên cứu |
| g10-scrumalliance | website Scrum Alliance | website hội viên |
| g11-nsf | website NSF | hành chính công |
| g12-camperplus | Camper+ (quản lý trại hè) | quản lý trại hè |
| g13-planningpoker | Planning Poker | công cụ agile |
| g14-datahub | DataHub | dữ liệu nghiên cứu |
| g16-mis | hệ thống thông tin thư viện đại học | thư viện |
| g17-cask | Cask CDAP | nền tảng dữ liệu |
| g18-neurohub | NeuroHub | dữ liệu nghiên cứu |
| g19-alfred | ALFRED (trợ lý cho người cao tuổi) | chăm sóc người cao tuổi |
| g21-badcamp | website sự kiện BADCamp | quản lý sự kiện |
| g22-rdadmp | RDA DMP Common Standards | dữ liệu nghiên cứu |
| g23-archivesspace | ArchivesSpace | lưu trữ |
| g24-unibath | kho dữ liệu Đại học Bath | dữ liệu nghiên cứu |
| g25-duraspace | DuraSpace / DSpace | kho tài liệu số |
| g26-racdam | Rockefeller Archive Center DAM | lưu trữ |
| g27-culrepo | kho tài liệu thư viện Đại học Cornell | thư viện |
| g28-zooniverse | Zooniverse | khoa học công dân |

## Ghi công (bắt buộc theo CC BY 4.0)

- Dalpiaz, F. (2018). *Requirements data sets (user stories)*. Mendeley Data, V1/V2.
  doi:10.17632/7zbk8zsd8y. Bản chi tiết: https://zenodo.org/records/13880060
- Dữ liệu User Story của bài báo *From Bugs to Benefits: Improving User Stories by Leveraging Crowd Knowledge with
  CrUISE-AC* (ICSE 2025). https://zenodo.org/records/12754330
- *User Stories for Library Management System* và *User Stories for Restaurant Management System*, SCOUT user
  experiments. https://zenodo.org/records/7529130

Người tổng hợp các bộ dữ liệu trên cho biết dữ liệu được thu thập từ nguồn công khai hoặc được doanh nghiệp cho phép
công bố. Nếu chủ sở hữu yêu cầu gỡ, liên hệ người tổng hợp tương ứng và xóa file khỏi repo.

## Lưu ý chất lượng

- Một số câu có lỗi chính tả gốc (ví dụ *recomendation*). Giữ nguyên trong file thô; không tự sửa ở bước làm sạch, để
  mô hình quen với câu viết thật.
- Một số vai trò viết liền (`OlderPerson`, `anonymoususer`). Bước làm sạch tách chữ hoa thường để so khớp, file thô
  giữ nguyên.
